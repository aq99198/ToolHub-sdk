package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aq99198/ToolHub-sdk/manifest"
)

type packageConfig struct {
	Platform string        `json:"platform"`
	Entry    string        `json:"entry"`
	CoreLock string        `json:"core_lock,omitempty"`
	Files    []packageFile `json:"files"`
}

type packageFile struct {
	Source     string `json:"source"`
	Target     string `json:"target,omitempty"`
	ZipEntry   string `json:"zip_entry,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	SHA256File string `json:"sha256_file,omitempty"`
}

func runPackage(args []string) error {
	flags := flag.NewFlagSet("package", flag.ContinueOnError)
	dir := flags.String("dir", ".", "包含 toolhub.json 的项目目录")
	config := flags.String("config", "toolhub.package.json", "打包清单路径（相对项目目录）")
	output := flags.String("out", "", "输出目录（默认 dist 下按工具、版本和平台命名）")
	profile := flags.String("profile", "", "下载 Core 使用的 ToolHub 开发者授权配置")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("package 不接受位置参数")
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	out, err := assemblePackage(root, packagePath(root, *config), *output, *profile)
	if err != nil {
		return err
	}
	fmt.Printf("成品包与发布清单已生成: %s\n", out)
	return nil
}

func assemblePackage(dir, configPath, output, profile string) (string, error) {
	m, err := manifest.Load(dir)
	if err != nil {
		return "", err
	}
	config, err := os.Open(configPath)
	if err != nil {
		return "", err
	}
	defer config.Close()
	var cfg packageConfig
	decoder := json.NewDecoder(config)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return "", fmt.Errorf("读取打包清单: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", fmt.Errorf("打包清单应包含一个 JSON 对象")
	}
	cfg.Platform = strings.ToLower(strings.TrimSpace(cfg.Platform))
	if cfg.Platform == "any" || !manifest.IsValidPlatform(cfg.Platform) || !m.HasPlatform(cfg.Platform) {
		return "", fmt.Errorf("打包平台 %q 未在 toolhub.json 声明或不是桌面目标", cfg.Platform)
	}
	if !validPackageMember(cfg.Entry) || len(cfg.Files) == 0 {
		return "", fmt.Errorf("打包清单需要有效的 entry 和 files")
	}

	stem := fmt.Sprintf("%s-%s-%s", m.ID, m.Version, strings.ReplaceAll(cfg.Platform, "/", "-"))
	if !validPackageMember(stem) {
		return "", fmt.Errorf("工具 ID、版本或平台不能用作包文件名")
	}
	if output == "" {
		output = filepath.Join("dist", stem)
	}
	out := packagePath(dir, output)
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("输出目录已存在: %s，请使用 --out 另选目录", out)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".thdev-package-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	content := filepath.Join(stage, "content")
	product := filepath.Join(stage, "product")
	if err := os.Mkdir(product, 0o755); err != nil {
		return "", err
	}

	var executables []string
	if cfg.CoreLock != "" {
		files, err := lockedCoreFiles(dir, cfg, profile)
		if err != nil {
			return "", fmt.Errorf("组装锁定的 Core: %w", err)
		}
		cfg.Files = append(cfg.Files, files...)
		if !strings.HasPrefix(cfg.Platform, "windows/") {
			executables = []string{cfg.Entry, files[0].Target}
		}
	}
	members := make([]string, 0, len(cfg.Files)+1)
	var sums strings.Builder
	seen := map[string]bool{"sha256sums": true}
	hasEntry := false
	for _, file := range cfg.Files {
		target := file.Target
		if target == "" {
			target = filepath.Base(file.Source)
			if file.ZipEntry != "" {
				target = path.Base(file.ZipEntry)
			}
		}
		key := strings.ToLower(target)
		if !validPackageMember(target) || seen[key] {
			return "", fmt.Errorf("包内文件名无效或重复: %q", target)
		}
		seen[key] = true
		hasEntry = hasEntry || target == cfg.Entry
		dst := filepath.Join(content, filepath.FromSlash(target))
		if err := stagePackageFile(dir, dst, file); err != nil {
			return "", fmt.Errorf("加入 %s: %w", target, err)
		}
		sha, err := fileSHA256(dst)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sums, "%s  %s\n", sha, target)
		members = append(members, target)
	}
	if !hasEntry {
		return "", fmt.Errorf("入口文件 %q 不在包内", cfg.Entry)
	}
	if err := os.WriteFile(filepath.Join(content, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		return "", err
	}
	members = append(members, "SHA256SUMS")
	zipName := stem + ".zip"
	zipPath := filepath.Join(product, zipName)
	if err := zipFileList(content, members, zipPath, executables...); err != nil {
		return "", err
	}
	sha, err := fileSHA256(zipPath)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(zipPath+".sha256", []byte(sha+"  "+zipName+"\n"), 0o644); err != nil {
		return "", err
	}
	m.Type = "generic"
	m.Platforms = []string{cfg.Platform}
	m.Artifact = zipName
	m.Entry = cfg.Entry
	m.Go = manifest.GoConfig{}
	m.Web = manifest.WebConfig{}
	if err := manifest.Save(product, m); err != nil {
		return "", err
	}
	if err := os.Rename(product, out); err != nil {
		return "", err
	}
	return out, nil
}

var coreReleaseTag = regexp.MustCompile(`^core-v[0-9]+\.[0-9]+\.[0-9]+$`)

func lockedCoreFiles(dir string, cfg packageConfig, profile string) ([]packageFile, error) {
	raw, err := os.ReadFile(packagePath(dir, cfg.CoreLock))
	if err != nil {
		return nil, err
	}
	var lock struct {
		Tag          string `json:"tag"`
		Platform     string `json:"platform"`
		SHA256       string `json:"sha256"`
		BinarySHA256 string `json:"binary_sha256"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, err
	}
	if !coreReleaseTag.MatchString(lock.Tag) {
		return nil, fmt.Errorf("无效的 Core 标签 %q，需要 core-vX.Y.Z", lock.Tag)
	}
	if lock.Platform != "" && lock.Platform != cfg.Platform {
		return nil, fmt.Errorf("Core 锁定平台 %q 与打包目标 %q 不一致", lock.Platform, cfg.Platform)
	}
	slug := strings.ReplaceAll(cfg.Platform, "/", "-")
	asset := coreAsset{strings.ToLower(lock.SHA256), strings.ToLower(lock.BinarySHA256)}
	if known, ok := coreAssets[slug]; ok && lock.Tag == coreTag {
		if asset.archiveSHA != known.archiveSHA || (asset.binarySHA != "" && asset.binarySHA != known.binarySHA) {
			return nil, fmt.Errorf("锁定的 SHA256 与已发布的 %s %s 不符", lock.Tag, cfg.Platform)
		}
		asset = known
	} else {
		for _, digest := range []string{asset.archiveSHA, asset.binarySHA} {
			b, err := hex.DecodeString(digest)
			if err != nil || len(b) != sha256.Size {
				return nil, fmt.Errorf("Core 锁文件需要 64 位十六进制的 sha256 和 binary_sha256")
			}
		}
		if lock.Platform == "" {
			return nil, fmt.Errorf("Core 锁文件缺少 platform")
		}
	}
	binary, err := cachedCore(lock.Tag, slug, asset, profile)
	if err != nil {
		return nil, err
	}
	coreTarget := path.Join(path.Dir(cfg.Entry), filepath.Base(binary))
	lockTarget := filepath.Base(cfg.CoreLock)
	if strings.EqualFold(cfg.Entry, coreTarget) || strings.EqualFold(cfg.Entry, lockTarget) {
		return nil, fmt.Errorf("应用入口与 Core 或锁文件同名")
	}
	return []packageFile{
		{Source: binary, Target: coreTarget, SHA256: asset.binarySHA},
		{Source: cfg.CoreLock, Target: lockTarget, SHA256: fmt.Sprintf("%x", sha256.Sum256(raw))},
	}, nil
}

func stagePackageFile(dir, dst string, cfg packageFile) error {
	if strings.TrimSpace(cfg.Source) == "" {
		return fmt.Errorf("缺少 source")
	}
	if cfg.SHA256File != "" {
		if cfg.SHA256 != "" {
			return fmt.Errorf("sha256 和 sha256_file 只需填写一项")
		}
		raw, err := os.ReadFile(packagePath(dir, cfg.SHA256File))
		if err != nil {
			return err
		}
		var lock struct {
			SHA256 string `json:"sha256"`
		}
		if err := json.Unmarshal(raw, &lock); err != nil {
			return err
		}
		if lock.SHA256 == "" {
			return fmt.Errorf("校验文件缺少 sha256")
		}
		cfg.SHA256 = lock.SHA256
	}
	if cfg.ZipEntry != "" && (!validPackageMember(cfg.ZipEntry) || cfg.SHA256 == "") {
		return fmt.Errorf("提取 ZIP 文件需要有效的 zip_entry 和 SHA256")
	}
	f, err := os.Open(packagePath(dir, cfg.Source))
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source 必须是普通文件")
	}
	if cfg.SHA256 != "" {
		want, err := hex.DecodeString(cfg.SHA256)
		if err != nil || len(want) != sha256.Size {
			return fmt.Errorf("SHA256 必须是 64 位十六进制字符串")
		}
		hash := sha256.New()
		if cfg.ZipEntry == "" {
			if err := copyPackageMember(dst, io.TeeReader(f, hash), info.Mode()); err != nil {
				return err
			}
		} else if _, err := io.Copy(hash, f); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(cfg.SHA256) {
			return fmt.Errorf("SHA256 不匹配: %s", cfg.Source)
		}
		if cfg.ZipEntry == "" {
			return nil
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if cfg.ZipEntry == "" {
		return copyPackageMember(dst, f, info.Mode())
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	var entry *zip.File
	for _, candidate := range zr.File {
		if candidate.Name == cfg.ZipEntry {
			if entry != nil || !candidate.Mode().IsRegular() {
				return fmt.Errorf("ZIP 文件项无效或重复: %s", cfg.ZipEntry)
			}
			entry = candidate
		}
	}
	if entry == nil {
		return fmt.Errorf("ZIP 缺少文件 %s", cfg.ZipEntry)
	}
	r, err := entry.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	return copyPackageMember(dst, r, entry.Mode())
}

func copyPackageMember(dst string, src io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, src)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func packagePath(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

func validPackageMember(name string) bool {
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(name) && !strings.ContainsAny(name, "\\:\r\n\t")
}
