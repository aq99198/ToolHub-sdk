// Package bundleupdate verifies and installs offline ToolHub Windows bundles.
package bundleupdate

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	coreName       = "toolhub-core.exe"
	lockName       = "windows-core.json"
	stagePrefix    = ".toolhub-bundle-"
	maxBundleBytes = 256 << 20
)

// Prepared holds only the verified program files, staged on the install volume.
type Prepared struct {
	Version     string
	stage       string
	entry       string
	originalSHA string
}

// Prepare verifies a ToolHub ZIP and its sibling SHA256 file before staging an upgrade.
func Prepare(packagePath, executable, appID, currentVersion string) (*Prepared, error) {
	entry := filepath.Base(executable)
	if !strings.EqualFold(filepath.Ext(entry), ".exe") || strings.EqualFold(entry, coreName) {
		return nil, errors.New("无效的 Windows 应用入口")
	}
	file, err := os.Open(packagePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBundleBytes {
		return nil, errors.New("更新包须为不超过 256 MiB 的普通文件")
	}
	checksum, err := os.Open(packagePath + ".sha256")
	if err != nil {
		return nil, fmt.Errorf("请将同名 .zip.sha256 文件与更新包放在一起: %w", err)
	}
	sumText, err := io.ReadAll(io.LimitReader(checksum, 4096))
	_ = checksum.Close()
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(sumText))
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return nil, err
	}
	if len(fields) == 0 || !strings.EqualFold(fields[0], fmt.Sprintf("%x", hash.Sum(nil))) {
		return nil, errors.New("更新包 SHA256 校验失败")
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, err
	}
	members := make(map[string]*zip.File, len(archive.File))
	for _, member := range archive.File {
		if !member.Mode().IsRegular() || member.Name != filepath.Base(member.Name) {
			continue
		}
		key := strings.ToLower(member.Name)
		if members[key] != nil {
			return nil, fmt.Errorf("更新包含重复文件 %s", member.Name)
		}
		members[key] = member
	}
	var pkg struct {
		ID        string   `json:"id"`
		Version   string   `json:"version"`
		Platforms []string `json:"platforms"`
	}
	if err := decodeMember(members["toolhub.json"], &pkg); err != nil {
		return nil, fmt.Errorf("读取更新包应用清单: %w", err)
	}
	if pkg.ID != appID || !slices.Contains(pkg.Platforms, "windows/amd64") {
		return nil, errors.New("更新包的应用或平台与当前程序不匹配")
	}
	current, next := "v"+currentVersion, "v"+pkg.Version
	if !semver.IsValid(current) || !semver.IsValid(next) || semver.Compare(next, current) <= 0 {
		return nil, fmt.Errorf("更新包版本 %s 须高于当前版本 %s", pkg.Version, currentVersion)
	}
	var lock struct {
		Platform  string `json:"platform"`
		BinarySHA string `json:"binary_sha256"`
	}
	if err := decodeMember(members[lockName], &lock); err != nil {
		return nil, fmt.Errorf("读取 Core 版本锁: %w", err)
	}
	if lock.Platform != "windows/amd64" {
		return nil, errors.New("Core 版本锁的平台与更新包不匹配")
	}
	f, err := openSmallMember(members["sha256sums"])
	if err != nil {
		return nil, fmt.Errorf("读取包内 SHA256SUMS: %w", err)
	}
	raw, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	sums := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		if hash, name, ok := strings.Cut(strings.TrimSpace(line), "  "); ok {
			sums[strings.ToLower(name)] = hash
		}
	}
	if !strings.EqualFold(lock.BinarySHA, sums[coreName]) {
		return nil, errors.New("Core 摘要与版本锁不一致")
	}
	originalSHA, err := fileSHA(executable)
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(executable), stagePrefix)
	if err != nil {
		return nil, err
	}
	p := &Prepared{Version: pkg.Version, stage: stage, entry: entry, originalSHA: originalSHA}
	for _, name := range p.files() {
		if err := stageMember(members[strings.ToLower(name)], filepath.Join(stage, name), sums[strings.ToLower(name)]); err != nil {
			p.Cleanup()
			return nil, fmt.Errorf("校验 %s: %w", name, err)
		}
	}
	return p, nil
}

func openSmallMember(member *zip.File) (io.ReadCloser, error) {
	if member == nil || member.UncompressedSize64 > 64<<10 {
		return nil, errors.New("更新包元数据缺失或过大")
	}
	return member.Open()
}

func decodeMember(member *zip.File, value any) error {
	r, err := openSmallMember(member)
	if err != nil {
		return err
	}
	defer r.Close()
	return json.NewDecoder(r).Decode(value)
}

func stageMember(member *zip.File, path, expected string) error {
	if member == nil || member.UncompressedSize64 > maxBundleBytes || len(expected) != sha256.Size*2 {
		return errors.New("文件或其有效摘要缺失")
	}
	in, err := member.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, maxBundleBytes+1))
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return err
	}
	if n > maxBundleBytes || !strings.EqualFold(expected, fmt.Sprintf("%x", hash.Sum(nil))) {
		return errors.New("包内文件 SHA256 校验失败")
	}
	return nil
}

func (p *Prepared) files() []string { return []string{coreName, lockName, p.entry} }

// Cleanup removes files staged by Prepare. Backups are kept separately.
func (p *Prepared) Cleanup() { _ = os.RemoveAll(p.stage) }

// Install swaps the verified bundle after the application and its bundled Core have exited.
// It returns the backup directory, including on a failed swap that required rollback.
func (p *Prepared) Install() (string, error) {
	dir := filepath.Dir(p.stage)
	lock := filepath.Join(dir, ".toolhub-bundle-lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		return "", fmt.Errorf("安装目录中已有更新正在应用，或上次更新异常退出: %w", err)
	}
	defer os.Remove(lock)
	if digest, err := fileSHA(filepath.Join(dir, p.entry)); err != nil || digest != p.originalSHA {
		return "", errors.New("当前程序在准备更新后已变更，请重新选择更新包")
	}
	for _, name := range p.files() {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if info != nil && !info.Mode().IsRegular() {
			return "", fmt.Errorf("拒绝替换非普通文件 %s", name)
		}
	}
	backup, err := os.MkdirTemp(dir, "toolhub-backup-")
	if err != nil {
		return "", err
	}
	var changed []string
	for _, name := range p.files() {
		dest := filepath.Join(dir, name)
		previous := filepath.Join(backup, name)
		if err := os.Rename(dest, previous); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return backup, errors.Join(err, rollback(dir, backup, changed))
		}
		changed = append(changed, name)
		if err := os.Rename(filepath.Join(p.stage, name), dest); err != nil {
			return backup, errors.Join(err, rollback(dir, backup, changed))
		}
	}
	return backup, nil
}

func fileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func rollback(dir, backup string, changed []string) error {
	var errs error
	for i := len(changed) - 1; i >= 0; i-- {
		name := changed[i]
		dest := filepath.Join(dir, name)
		if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
			continue
		}
		if err := os.Rename(filepath.Join(backup, name), dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}
