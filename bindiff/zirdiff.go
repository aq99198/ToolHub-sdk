package bindiff

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// DirDeltaFormat identifies a ToolHub cross-platform directory delta archive ("THZDIFF1").
	// It is stored as a standard ZIP containing DirDeltaManifestFile plus per-file THDIFF01
	// binary patches and added/replaced file payloads. Unchanged files are recorded as "reuse"
	// (0 bytes transferred) and verified via SHA-256 on both old and new versions.
	DirDeltaFormat       = "THZDIFF1"
	DirDeltaManifestFile = ".toolhub-delta.json"

	dirPatchMinBytes = 4096
)

// DirDeltaManifest describes how to reconstruct a new directory tree from an installed old tree.
type DirDeltaManifest struct {
	Format    string          `json:"format"`     // "THZDIFF1"
	OldSHA256 string          `json:"old_sha256"` // SHA-256 of the source full archive
	NewSHA256 string          `json:"new_sha256"` // SHA-256 of the target full archive
	Files     []DirDeltaEntry `json:"files"`
}

// DirDeltaEntry describes the reconstruction rule for one relative path in the target directory.
type DirDeltaEntry struct {
	Path       string `json:"path"`                  // POSIX relative path (e.g. "app.exe", "Contents/MacOS/app")
	Action     string `json:"action"`                // "reuse" | "patch" | "replace" | "symlink"
	Mode       uint32 `json:"mode"`                  // Unix permission bits (e.g. 0755, 0644)
	Size       int64  `json:"size"`                  // target uncompressed size in bytes
	OldSHA256  string `json:"old_sha256,omitempty"`  // expected source file SHA-256 ("reuse" & "patch")
	NewSHA256  string `json:"new_sha256,omitempty"`  // expected target file SHA-256 (all regular files)
	BlobPath   string `json:"blob_path,omitempty"`   // member path inside delta archive ("patch" & "replace")
	LinkTarget string `json:"link_target,omitempty"` // symlink target ("symlink")
}

type zipMember struct {
	relPath    string
	mode       fs.FileMode
	data       []byte
	sha256     string
	isSymlink  bool
	linkTarget string
}

// DiffZip compares two multi-file ZIP archives (oldZipPath -> newZipPath) and writes a compact
// cross-platform THZDIFF1 directory delta archive to outPatchPath.
// Unchanged files (e.g. toolhub-core, DLLs, dylibs, bundled tools) take 0 payload bytes, while
// modified binaries (>= 4 KiB) use per-file THDIFF01 binary patching when smaller than replacement.
func DiffZip(oldZipPath, newZipPath, outPatchPath, entry string) (int64, error) {
	oldArchiveSHA, err := sha256FileHex(oldZipPath)
	if err != nil {
		return 0, fmt.Errorf("计算旧归档 SHA256 失败: %w", err)
	}
	newArchiveSHA, err := sha256FileHex(newZipPath)
	if err != nil {
		return 0, fmt.Errorf("计算新归档 SHA256 失败: %w", err)
	}
	oldFiles, err := readNormalizedZipMembers(oldZipPath, entry)
	if err != nil {
		return 0, fmt.Errorf("读取旧归档内容失败: %w", err)
	}
	newFiles, err := readNormalizedZipMembers(newZipPath, entry)
	if err != nil {
		return 0, fmt.Errorf("读取新归档内容失败: %w", err)
	}
	if len(newFiles) == 0 {
		return 0, errors.New("新归档为空，无法生成目录差分")
	}

	keys := make([]string, 0, len(newFiles))
	for k := range newFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var outBuf bytes.Buffer
	zw := zip.NewWriter(&outBuf)
	manifest := DirDeltaManifest{
		Format:    DirDeltaFormat,
		OldSHA256: oldArchiveSHA,
		NewSHA256: newArchiveSHA,
		Files:     make([]DirDeltaEntry, 0, len(keys)),
	}

	blobIndex := 0
	for _, rel := range keys {
		nf := newFiles[rel]
		perm := uint32(nf.mode.Perm())
		if perm == 0 {
			perm = 0o644
		}

		if nf.isSymlink {
			manifest.Files = append(manifest.Files, DirDeltaEntry{
				Path:       rel,
				Action:     "symlink",
				Mode:       perm,
				LinkTarget: nf.linkTarget,
			})
			continue
		}

		if of, ok := oldFiles[rel]; ok && !of.isSymlink {
			if of.sha256 == nf.sha256 {
				manifest.Files = append(manifest.Files, DirDeltaEntry{
					Path:      rel,
					Action:    "reuse",
					Mode:      perm,
					Size:      int64(len(nf.data)),
					OldSHA256: of.sha256,
					NewSHA256: nf.sha256,
				})
				continue
			}

			if len(of.data) >= dirPatchMinBytes && len(nf.data) >= dirPatchMinBytes {
				if patchBytes, pErr := Diff(of.data, nf.data); pErr == nil && len(patchBytes) > 0 {
					// Only store binary patch when smaller than storing deflated replacement.
					deflatedSize := deflatedByteLen(nf.data)
					if len(patchBytes) < deflatedSize*90/100 {
						blobPath := fmt.Sprintf("patches/%04d.patch", blobIndex)
						blobIndex++
						if err := writeZipBlob(zw, blobPath, patchBytes, zip.Store); err != nil {
							_ = zw.Close()
							return 0, err
						}
						manifest.Files = append(manifest.Files, DirDeltaEntry{
							Path:      rel,
							Action:    "patch",
							Mode:      perm,
							Size:      int64(len(nf.data)),
							OldSHA256: of.sha256,
							NewSHA256: nf.sha256,
							BlobPath:  blobPath,
						})
						continue
					}
				}
			}
		}

		blobPath := fmt.Sprintf("files/%04d.bin", blobIndex)
		blobIndex++
		if err := writeZipBlob(zw, blobPath, nf.data, zip.Deflate); err != nil {
			_ = zw.Close()
			return 0, err
		}
		manifest.Files = append(manifest.Files, DirDeltaEntry{
			Path:      rel,
			Action:    "replace",
			Mode:      perm,
			Size:      int64(len(nf.data)),
			NewSHA256: nf.sha256,
			BlobPath:  blobPath,
		})
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		return 0, err
	}
	if err := writeZipBlob(zw, DirDeltaManifestFile, append(manifestBytes, '\n'), zip.Deflate); err != nil {
		_ = zw.Close()
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}

	if err := os.WriteFile(outPatchPath, outBuf.Bytes(), 0o644); err != nil {
		return 0, fmt.Errorf("写入目录差分补丁失败: %w", err)
	}
	return int64(outBuf.Len()), nil
}

// IsDirDeltaPatch reports whether patchPath is a THZDIFF1 directory delta archive.
func IsDirDeltaPatch(patchPath string) bool {
	r, err := zip.OpenReader(patchPath)
	if err != nil {
		return false
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == DirDeltaManifestFile {
			return true
		}
	}
	return false
}

// ApplyDirPatch reconstructs the target directory tree inside dstDir by applying a THZDIFF1
// directory delta patch against an existing read-only oldDir.
// Every reused, patched, and replaced file is strictly SHA-256 verified before returning.
func ApplyDirPatch(oldDir, patchZipPath, dstDir string) (*DirDeltaManifest, error) {
	r, err := zip.OpenReader(patchZipPath)
	if err != nil {
		return nil, fmt.Errorf("打开目录差分补丁失败: %w", err)
	}
	defer r.Close()

	byName := make(map[string]*zip.File, len(r.File))
	for _, f := range r.File {
		byName[f.Name] = f
	}
	mf, ok := byName[DirDeltaManifestFile]
	if !ok {
		return nil, errors.New("补丁缺少目录差分清单 " + DirDeltaManifestFile)
	}
	rawManifest, err := readZipEntryBytes(mf)
	if err != nil {
		return nil, fmt.Errorf("读取目录差分清单失败: %w", err)
	}
	var manifest DirDeltaManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return nil, fmt.Errorf("解析目录差分清单失败: %w", err)
	}
	if manifest.Format != DirDeltaFormat {
		return nil, fmt.Errorf("不支持的目录差分格式: %q", manifest.Format)
	}
	if len(manifest.Files) == 0 {
		return nil, errors.New("目录差分清单为空")
	}

	cleanOld := filepath.Clean(oldDir)
	cleanDst := filepath.Clean(dstDir)
	if err := os.MkdirAll(cleanDst, 0o755); err != nil {
		return nil, fmt.Errorf("创建目标目录失败: %w", err)
	}

	for _, entry := range manifest.Files {
		if !validRelPath(entry.Path) {
			return nil, fmt.Errorf("检测到非法差分路径: %q", entry.Path)
		}
		dstPath := filepath.Join(cleanDst, filepath.FromSlash(entry.Path))
		if !isPathWithin(cleanDst, dstPath) {
			return nil, fmt.Errorf("目标路径越界: %q", entry.Path)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return nil, err
		}

		mode := normalizeFileMode(entry.Mode)
		switch entry.Action {
		case "reuse":
			srcPath := filepath.Join(cleanOld, filepath.FromSlash(entry.Path))
			if !isPathWithin(cleanOld, srcPath) {
				return nil, fmt.Errorf("源路径越界: %q", entry.Path)
			}
			actualOld, err := sha256FileHex(srcPath)
			if err != nil {
				return nil, fmt.Errorf("复用本地文件失败 (%s): %w", entry.Path, err)
			}
			wantSHA := strings.ToLower(strings.TrimSpace(entry.NewSHA256))
			if wantSHA == "" {
				wantSHA = strings.ToLower(strings.TrimSpace(entry.OldSHA256))
			}
			if actualOld != wantSHA {
				return nil, fmt.Errorf("本地文件已变动无法复用 (%s): 期望 %s, 实际 %s", entry.Path, shortDigest(wantSHA), shortDigest(actualOld))
			}
			if err := copyVerifiedFile(srcPath, dstPath, mode, wantSHA); err != nil {
				return nil, err
			}

		case "patch":
			srcPath := filepath.Join(cleanOld, filepath.FromSlash(entry.Path))
			if !isPathWithin(cleanOld, srcPath) {
				return nil, fmt.Errorf("源路径越界: %q", entry.Path)
			}
			oldBytes, err := os.ReadFile(srcPath)
			if err != nil {
				return nil, fmt.Errorf("读取待差分旧文件失败 (%s): %w", entry.Path, err)
			}
			if entry.OldSHA256 != "" && sha256BytesHex(oldBytes) != strings.ToLower(strings.TrimSpace(entry.OldSHA256)) {
				return nil, fmt.Errorf("待差分旧文件 SHA256 不匹配 (%s)", entry.Path)
			}
			blob, ok := byName[entry.BlobPath]
			if !ok {
				return nil, fmt.Errorf("差分包缺少补丁成员: %s", entry.BlobPath)
			}
			patchBytes, err := readZipEntryBytes(blob)
			if err != nil {
				return nil, fmt.Errorf("读取文件补丁失败 (%s): %w", entry.Path, err)
			}
			newBytes, err := Patch(oldBytes, patchBytes)
			if err != nil {
				return nil, fmt.Errorf("还原文件补丁失败 (%s): %w", entry.Path, err)
			}
			wantNew := strings.ToLower(strings.TrimSpace(entry.NewSHA256))
			if wantNew != "" && sha256BytesHex(newBytes) != wantNew {
				return nil, fmt.Errorf("差分还原后 SHA256 不匹配 (%s)", entry.Path)
			}
			if err := writeFileMode(dstPath, newBytes, mode); err != nil {
				return nil, err
			}

		case "replace":
			blob, ok := byName[entry.BlobPath]
			if !ok {
				return nil, fmt.Errorf("差分包缺少文件成员: %s", entry.BlobPath)
			}
			newBytes, err := readZipEntryBytes(blob)
			if err != nil {
				return nil, fmt.Errorf("读取新增文件失败 (%s): %w", entry.Path, err)
			}
			wantNew := strings.ToLower(strings.TrimSpace(entry.NewSHA256))
			if wantNew != "" && sha256BytesHex(newBytes) != wantNew {
				return nil, fmt.Errorf("新增文件 SHA256 不匹配 (%s)", entry.Path)
			}
			if err := writeFileMode(dstPath, newBytes, mode); err != nil {
				return nil, err
			}

		case "symlink":
			target := strings.TrimSpace(entry.LinkTarget)
			if target == "" || filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
				return nil, fmt.Errorf("非法符号链接目标 (%s -> %q)", entry.Path, target)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(dstPath), filepath.FromSlash(target)))
			if !isPathWithin(cleanDst, resolved) {
				return nil, fmt.Errorf("符号链接目标越界 (%s -> %q)", entry.Path, target)
			}
			_ = os.Remove(dstPath)
			if err := os.Symlink(target, dstPath); err != nil {
				return nil, fmt.Errorf("重建符号链接失败 (%s): %w", entry.Path, err)
			}

		default:
			return nil, fmt.Errorf("不支持的差分动作 %q (%s)", entry.Action, entry.Path)
		}
	}
	return &manifest, nil
}

func readNormalizedZipMembers(zipPath, entry string) (map[string]zipMember, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	rawMembers := make([]zipMember, 0, len(r.File))
	for _, f := range r.File {
		name := strings.TrimPrefix(path.Clean(strings.ReplaceAll(f.Name, "\\", "/")), "/")
		if name == "" || name == "." {
			continue
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !validRelPath(name) {
			return nil, fmt.Errorf("压缩包包含非法路径: %s", f.Name)
		}
		data, err := readZipEntryBytes(f)
		if err != nil {
			return nil, err
		}
		isSym := f.Mode()&fs.ModeSymlink != 0
		m := zipMember{
			relPath:   name,
			mode:      f.Mode(),
			isSymlink: isSym,
		}
		if isSym {
			m.linkTarget = strings.TrimSpace(string(data))
		} else {
			m.data = data
			m.sha256 = sha256BytesHex(data)
		}
		rawMembers = append(rawMembers, m)
	}

	// Mirror installer.flattenIfNeeded: if all files share one single top-level directory
	// and entry (if specified) does not live at root, strip that top-level directory prefix.
	stripPrefix := detectSingleRootPrefix(rawMembers, entry)

	out := make(map[string]zipMember, len(rawMembers))
	for _, m := range rawMembers {
		rel := m.relPath
		if stripPrefix != "" {
			rel = strings.TrimPrefix(rel, stripPrefix)
		}
		if !validRelPath(rel) {
			return nil, fmt.Errorf("规范化后路径无效: %s", rel)
		}
		m.relPath = rel
		out[rel] = m
	}
	return out, nil
}

func detectSingleRootPrefix(members []zipMember, entry string) string {
	if len(members) == 0 {
		return ""
	}
	cleanEntry := strings.TrimPrefix(path.Clean(strings.ReplaceAll(strings.TrimSpace(entry), "\\", "/")), "/")
	if cleanEntry == "." {
		cleanEntry = ""
	}
	var root string
	for _, m := range members {
		if cleanEntry != "" && m.relPath == cleanEntry {
			return ""
		}
		idx := strings.IndexByte(m.relPath, '/')
		if idx <= 0 {
			return ""
		}
		seg := m.relPath[:idx]
		if root == "" {
			root = seg
		} else if root != seg {
			return ""
		}
	}
	if root == "" {
		return ""
	}
	prefix := root + "/"
	if cleanEntry != "" {
		foundEntry := false
		for _, m := range members {
			if strings.TrimPrefix(m.relPath, prefix) == cleanEntry {
				foundEntry = true
				break
			}
		}
		if !foundEntry {
			return ""
		}
	}
	return prefix
}

func writeZipBlob(zw *zip.Writer, name string, data []byte, method uint16) error {
	hdr := &zip.FileHeader{
		Name:   name,
		Method: method,
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readZipEntryBytes(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func deflatedByteLen(data []byte) int {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_ = writeZipBlob(zw, "x", data, zip.Deflate)
	_ = zw.Close()
	return buf.Len()
}

func validRelPath(p string) bool {
	if p == "" || p == "." || strings.ContainsAny(p, "\\:\r\n\t") {
		return false
	}
	return fs.ValidPath(p)
}

func isPathWithin(baseDir, targetPath string) bool {
	base := filepath.Clean(baseDir)
	target := filepath.Clean(targetPath)
	if target == base {
		return false
	}
	return strings.HasPrefix(target, base+string(os.PathSeparator))
}

func normalizeFileMode(m uint32) os.FileMode {
	perm := os.FileMode(m) & os.ModePerm
	if perm == 0 {
		return 0o644
	}
	return perm | 0o600
}

func writeFileMode(dstPath string, data []byte, mode os.FileMode) error {
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dstPath, mode)
}

func copyVerifiedFile(srcPath, dstPath string, mode os.FileMode, wantSHA string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(dstPath, mode); err != nil {
		return err
	}
	if wantSHA != "" && hex.EncodeToString(h.Sum(nil)) != wantSHA {
		_ = os.Remove(dstPath)
		return fmt.Errorf("复用文件复制校验失败 (%s)", filepath.Base(dstPath))
	}
	return nil
}

func sha256BytesHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sha256FileHex(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func shortDigest(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
