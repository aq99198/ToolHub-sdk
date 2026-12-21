package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aq99198/ToolHub-sdk/manifest"
	"github.com/aq99198/ToolHub-sdk/winres"
)

type buildResult struct {
	TargetPlatform   string // "windows/amd64" | "darwin/arm64" | "darwin/amd64" | "linux/amd64" | "any"
	UploadFile       string // actual file to PUT to gateway (.exe.gz / .gz / .html.gz / .zip / .exe)
	OriginalFilename string
	PackageType      string // "exe" | "bin" | "web" | "zip"
	Compressed       string // "" | "gzip"
	Entry            string
	RawSHA256        string
	UploadSize       int64
}

func validateBuildResult(res *buildResult, m *manifest.Manifest) error {
	if res == nil {
		return fmt.Errorf("构建产物为空")
	}
	if !manifest.IsValidPlatform(res.TargetPlatform) {
		return fmt.Errorf("构建产物的目标平台无效: %q", res.TargetPlatform)
	}
	if !m.HasPlatform(res.TargetPlatform) {
		return fmt.Errorf("构建产物平台 %q 不在 toolhub.json 声明的 platforms (%v) 范围内", res.TargetPlatform, m.Platforms)
	}
	if len(res.RawSHA256) != 64 {
		return fmt.Errorf("平台 %s 缺少有效的 64 位 SHA-256 摘要", res.TargetPlatform)
	}
	if res.UploadSize <= 0 {
		return fmt.Errorf("平台 %s 的上传文件为空", res.TargetPlatform)
	}
	lowName := strings.ToLower(res.OriginalFilename)
	if res.TargetPlatform == "any" {
		if res.PackageType != "web" && res.PackageType != "deskapp" {
			return fmt.Errorf("平台 any 仅允许 web 或 deskapp 工具，当前形态为 %s", res.PackageType)
		}
	} else if strings.HasPrefix(res.TargetPlatform, "windows/") {
		if res.PackageType == "bin" {
			return fmt.Errorf("Windows 平台 %s 不支持无后缀 bin 包，需为 .exe/.exe.gz/.zip", res.TargetPlatform)
		}
	} else {
		if res.PackageType == "exe" || strings.HasSuffix(lowName, ".exe") || strings.HasSuffix(lowName, ".exe.gz") {
			return fmt.Errorf("规则拦截：非 Windows 平台 %s 禁止上报 .exe 安装包 (%s)", res.TargetPlatform, res.OriginalFilename)
		}
	}
	return nil
}

func buildProject(dir string, m *manifest.Manifest) (*buildResult, error) {
	results, err := buildProjectForPlatforms(dir, m, "")
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("未产出任何平台的构建文件")
	}
	return results[0], nil
}

func buildProjectForPlatforms(dir string, m *manifest.Manifest, onlyPlatform string) ([]*buildResult, error) {
	m.Normalize()
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("清单规则检查未通过: %w", err)
	}

	targets := m.Platforms
	if p := strings.ToLower(strings.TrimSpace(onlyPlatform)); p != "" {
		if !manifest.IsValidPlatform(p) {
			return nil, fmt.Errorf("无效的 --platform 参数 %q（可选: %s）", onlyPlatform, strings.Join(manifest.ValidPlatforms, " / "))
		}
		if !m.HasPlatform(p) {
			return nil, fmt.Errorf("平台 %q 未在 toolhub.json 的 platforms (%v) 中声明，请先在配置文件中添加", p, m.Platforms)
		}
		targets = []string{p}
	}

	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return nil, err
	}

	switch m.Type {
	case "go-web", "go-native":
		results := make([]*buildResult, 0, len(targets))
		for _, plat := range targets {
			res, err := buildGoProjectForPlatform(dir, distDir, m, plat)
			if err != nil {
				return nil, fmt.Errorf("平台 [%s] 编译失败: %w", plat, err)
			}
			if err := validateBuildResult(res, m); err != nil {
				return nil, err
			}
			results = append(results, res)
		}
		return results, nil
	case "deskapp":
		res, err := buildDeskAppProject(dir, distDir, m)
		if err != nil {
			return nil, err
		}
		res.TargetPlatform = "any"
		if err := validateBuildResult(res, m); err != nil {
			return nil, err
		}
		return []*buildResult{res}, nil
	case "web":
		res, err := buildWebProject(dir, distDir, m)
		if err != nil {
			return nil, err
		}
		res.TargetPlatform = "any"
		if err := validateBuildResult(res, m); err != nil {
			return nil, err
		}
		return []*buildResult{res}, nil
	case "generic":
		res, err := buildGenericProject(dir, distDir, m)
		if err != nil {
			return nil, err
		}
		res.TargetPlatform = targets[0]
		if err := validateBuildResult(res, m); err != nil {
			return nil, err
		}
		return []*buildResult{res}, nil
	default:
		return nil, fmt.Errorf("不支持的构建类型: %s", m.Type)
	}
}

func buildGoProjectForPlatform(dir, distDir string, m *manifest.Manifest, targetPlatform string) (*buildResult, error) {
	goos, goarch, ok := manifest.ParsePlatform(targetPlatform)
	if !ok {
		return nil, fmt.Errorf("无效的 Go 目标平台: %s", targetPlatform)
	}
	mainPkg := strings.TrimSpace(m.Go.MainPkg)
	if mainPkg == "" {
		mainPkg = "."
	}
	pkgDir := filepath.Join(dir, filepath.FromSlash(mainPkg))

	isWin := goos == "windows"
	if isWin {
		var iconICO []byte
		if strings.TrimSpace(m.Go.IconICO) != "" {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(m.Go.IconICO)))
			if err != nil {
				return nil, fmt.Errorf("读取图标文件 %s 失败: %w", m.Go.IconICO, err)
			}
			iconICO = b
		}

		sysoPath := filepath.Join(pkgDir, "rsrc_thdev_windows_amd64.syso")
		if err := winres.WriteSysoAMD64(sysoPath, winres.VersionInfo{
			Version:          m.Version,
			FileDescription:  m.Name,
			ProductName:      m.Name,
			InternalName:     m.ID,
			OriginalFilename: m.ID + ".exe",
			CompanyName:      "ToolHub",
			Comments:         m.Summary,
			IconICO:          iconICO,
		}); err != nil {
			return nil, fmt.Errorf("生成 Windows PE 版本资源失败: %w", err)
		}
		defer os.Remove(sysoPath)
	}

	commit := detectGitCommit(dir)
	buildTime := time.Now().UTC().Format(time.RFC3339)
	ldPrefix := `-s -w`
	if isWin {
		ldPrefix = `-s -w -H=windowsgui`
	}
	ldflags := fmt.Sprintf(
		`%s -X '%s/buildinfo.AppID=%s' -X '%s/buildinfo.AppName=%s' -X '%s/buildinfo.Version=%s' -X '%s/buildinfo.Commit=%s' -X '%s/buildinfo.BuildTime=%s'`,
		ldPrefix,
		sdkModulePath, escapeLD(m.ID),
		sdkModulePath, escapeLD(m.Name),
		sdkModulePath, escapeLD(m.Version),
		sdkModulePath, escapeLD(commit),
		sdkModulePath, escapeLD(buildTime),
	)

	var binName, gzName, pkgType, entryName string
	if isWin {
		binName = m.ID + ".exe"
		gzName = fmt.Sprintf("%s-%s.exe.gz", m.ID, m.Version)
		pkgType = "exe"
		entryName = binName
	} else {
		binName = fmt.Sprintf("%s-%s-%s", m.ID, goos, goarch)
		gzName = fmt.Sprintf("%s-%s-%s-%s.gz", m.ID, m.Version, goos, goarch)
		pkgType = "bin"
		entryName = m.ID
	}
	binPath := filepath.Join(distDir, binName)
	stagePath := binPath + ".build.tmp"
	_ = os.Remove(stagePath)

	cgoVal := "0"
	if runtime.GOOS == "darwin" && goos == "darwin" {
		// macOS 原生蓝牙 (CoreBluetooth/cbgo) 与串口枚举 (IOKit) 需要 CGO
		cgoVal = "1"
	}

	buildArgs := []string{"build", "-trimpath"}
	if m.Type == "go-native" {
		// Pure native MyGo GPU tools never use inspector, WebView2, or built-in downloader (~0.8MB raw savings, zero runtime risk).
		buildArgs = append(buildArgs, "-tags", "mygo_noinspector,mygo_nowebview,mygo_nodownload")
	}
	buildArgs = append(buildArgs, "-ldflags", ldflags, "-o", stagePath, mainPkg)
	cmd := exec.Command("go", buildArgs...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED="+cgoVal, "GOOS="+goos, "GOARCH="+goarch)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	fmt.Printf("正在编译 [%s] 可执行文件: %s (v%s, CGO=%s)...\n", targetPlatform, binName, m.Version, cgoVal)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(stagePath)
		if goos == "darwin" && runtime.GOOS != "darwin" {
			return nil, fmt.Errorf("go build (%s) 失败: %w（提示：若该工具依赖 macOS 原生蓝牙/串口框架 CoreBluetooth/IOKit，需在 macOS 环境下运行 thdev publish --platform %s）", targetPlatform, err, targetPlatform)
		}
		return nil, fmt.Errorf("go build (%s) 失败: %w", targetPlatform, err)
	}

	if runtime.GOOS == "darwin" && goos == "darwin" {
		// Apple Silicon 必须对 Mach-O 执行临时签名 (ad-hoc signing)，否则下载后直接启动会被系统 SIGKILL
		signCmd := exec.Command("codesign", "--force", "--sign", "-", stagePath)
		signCmd.Stdout = os.Stdout
		signCmd.Stderr = os.Stderr
		if err := signCmd.Run(); err != nil {
			_ = os.Remove(stagePath)
			return nil, fmt.Errorf("macOS ad-hoc 签名失败: %w", err)
		}
	}

	rawSHA, err := fileSHA256(stagePath)
	if err != nil {
		_ = os.Remove(stagePath)
		return nil, err
	}

	gzPath := filepath.Join(distDir, gzName)
	gzSize, err := gzipFile(stagePath, gzPath)
	if err != nil {
		_ = os.Remove(stagePath)
		return nil, fmt.Errorf("gzip 压缩失败: %w", err)
	}

	// Atomically promote staged binary to dist/<binName>; if Windows locks a running .exe, skip overwrite gracefully so hot-update release succeeds!
	if err := os.Rename(stagePath, binPath); err != nil {
		_ = os.Remove(stagePath)
		fmt.Printf("  提示: %s 当前正在运行，已跳过直接覆盖（已生成压缩包与更新源，运行中程序可直接热更新）\n", binName)
	}

	return &buildResult{
		TargetPlatform:   targetPlatform,
		UploadFile:       gzPath,
		OriginalFilename: gzName,
		PackageType:      pkgType,
		Compressed:       "gzip",
		Entry:            entryName,
		RawSHA256:        rawSHA,
		UploadSize:       gzSize,
	}, nil
}

func buildWebProject(dir, distDir string, m *manifest.Manifest) (*buildResult, error) {
	if cmdStr := strings.TrimSpace(m.Web.BuildCmd); cmdStr != "" {
		fmt.Printf("执行前端构建命令: %s\n", cmdStr)
		var c *exec.Cmd
		if os.PathSeparator == '\\' {
			c = exec.Command("cmd", "/C", cmdStr)
		} else {
			c = exec.Command("sh", "-c", cmdStr)
		}
		c.Dir = dir
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if err := c.Run(); err != nil {
			return nil, fmt.Errorf("前端构建命令失败: %w", err)
		}
	}

	srcDir := filepath.Join(dir, filepath.FromSlash(m.Web.Dir))
	entryRel := strings.TrimLeft(filepath.ToSlash(strings.TrimSpace(m.Web.Entry)), "/")
	if entryRel == "" {
		entryRel = "index.html"
	}
	entryPath := filepath.Join(srcDir, filepath.FromSlash(entryRel))
	if st, err := os.Stat(entryPath); err != nil || st.IsDir() {
		return nil, fmt.Errorf("找不到 Web 入口文件: %s", entryPath)
	}

	var webFiles []string
	err := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() {
			base := d.Name()
			if slashRel == ".agents" || base == ".git" || base == "node_modules" || base == "dist" && filepath.Clean(p) == filepath.Clean(distDir) {
				return filepath.SkipDir
			}
			return nil
		}
		base := d.Name()
		if base == manifest.FileName || base == ".gitignore" || base == "AGENTS.md" || strings.HasSuffix(strings.ToLower(base), ".log") {
			return nil
		}
		webFiles = append(webFiles, slashRel)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Single standalone HTML file -> gzip directly as .html.gz
	if len(webFiles) == 1 && strings.EqualFold(webFiles[0], entryRel) && (strings.HasSuffix(strings.ToLower(entryRel), ".html") || strings.HasSuffix(strings.ToLower(entryRel), ".htm")) {
		rawSHA, err := fileSHA256(entryPath)
		if err != nil {
			return nil, err
		}
		gzName := fmt.Sprintf("%s-%s.html.gz", m.ID, m.Version)
		gzPath := filepath.Join(distDir, gzName)
		gzSize, err := gzipFile(entryPath, gzPath)
		if err != nil {
			return nil, err
		}
		return &buildResult{
			UploadFile:       gzPath,
			OriginalFilename: gzName,
			PackageType:      "web",
			Compressed:       "gzip",
			Entry:            filepath.Base(entryRel),
			RawSHA256:        rawSHA,
			UploadSize:       gzSize,
		}, nil
	}

	// Multi-file Web bundle -> pack into .zip with package_type="web"
	zipName := fmt.Sprintf("%s-%s.zip", m.ID, m.Version)
	zipPath := filepath.Join(distDir, zipName)
	if err := zipFileList(srcDir, webFiles, zipPath); err != nil {
		return nil, fmt.Errorf("打包 Web zip 失败: %w", err)
	}
	rawSHA, err := fileSHA256(zipPath)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(zipPath)
	if err != nil {
		return nil, err
	}
	return &buildResult{
		UploadFile:       zipPath,
		OriginalFilename: zipName,
		PackageType:      "web",
		Compressed:       "",
		Entry:            entryRel,
		RawSHA256:        rawSHA,
		UploadSize:       fi.Size(),
	}, nil
}

type deskAppScheduleAction struct {
	Action      string `json:"action"`
	Label       string `json:"label"`
	Desc        string `json:"desc,omitempty"`
	DefaultCron string `json:"default_cron,omitempty"`
}

type deskAppSpec struct {
	Title           string                  `json:"title"`
	Version         string                  `json:"version,omitempty"`
	Width           int                     `json:"width,omitempty"`
	Height          int                     `json:"height,omitempty"`
	MinWidth        int                     `json:"min_width,omitempty"`
	MinHeight       int                     `json:"min_height,omitempty"`
	Preset          string                  `json:"preset,omitempty"`
	Permissions     []string                `json:"permissions,omitempty"`
	ScheduleActions []deskAppScheduleAction `json:"schedule_actions,omitempty"`
	Nav             []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"nav,omitempty"`
}

func validateDeskAppPermission(raw string) error {
	p := strings.TrimSpace(raw)
	low := strings.ToLower(p)
	if p == "" {
		return fmt.Errorf("app.json permissions 包含空项")
	}
	switch low {
	case "fs:scoped_dir",
		"connector:sheets.read", "connector:sheets.write",
		"connector:mail.read", "connector:mail.write",
		"connector:feishu.read", "connector:feishu.write",
		"connector:mcp.*":
		return nil
	}
	if strings.HasPrefix(low, "connector:mcp.") {
		srv := strings.TrimPrefix(low, "connector:mcp.")
		if srv == "" || strings.ContainsAny(srv, `/\:`) || strings.Contains(srv, "..") {
			return fmt.Errorf("app.json 外部 MCP 权限标识非法: %q", p)
		}
		return nil
	}
	if strings.HasPrefix(low, "web:") {
		pat := strings.TrimSpace(p[4:])
		if pat == "" {
			return fmt.Errorf("app.json web 权限缺少 URL 模式: %q", p)
		}
		if !strings.HasPrefix(strings.ToLower(pat), "https://") {
			return fmt.Errorf("app.json web 权限仅允许 https:// 模式: %q", p)
		}
		return nil
	}
	return fmt.Errorf("app.json 包含未识别的权限键: %q（可选 fs:scoped_dir、connector:sheets|mail|feishu.read|write、connector:mcp.<slug>、web:https://...）", p)
}

func validateDeskAppScheduleExpr(raw string) error {
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return nil
	}
	low := strings.ToLower(expr)
	if strings.HasPrefix(low, "@every ") || low == "@hourly" || strings.HasPrefix(low, "@daily ") {
		return nil
	}
	if len(strings.Fields(expr)) == 5 {
		return nil
	}
	return fmt.Errorf("app.json schedule_actions.default_cron 格式无效: %q（支持 @every 30m / @hourly / @daily 09:00 / 5 段 cron）", expr)
}

func validateDeskAppBundle(dir string, m *manifest.Manifest) error {
	specPath := filepath.Join(dir, "app.json")
	rawSpec, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("找不到 deskapp 清单文件 app.json: %w", err)
	}
	rawSpec = bytes.TrimPrefix(rawSpec, []byte{0xEF, 0xBB, 0xBF})
	var spec deskAppSpec
	if err := json.Unmarshal(rawSpec, &spec); err != nil {
		return fmt.Errorf("app.json 格式无效: %w", err)
	}
	if strings.TrimSpace(spec.Title) == "" {
		return fmt.Errorf("app.json 缺少有效的 title 字段")
	}
	if m != nil && strings.TrimSpace(spec.Version) != "" && manifest.CompareVersion(spec.Version, m.Version) != 0 {
		fmt.Printf("! 提示：app.json version (%s) 与 toolhub.json version (%s) 不一致，建议保持同步\n", spec.Version, m.Version)
	}
	if spec.Preset != "" {
		switch strings.ToLower(strings.TrimSpace(spec.Preset)) {
		case "blue", "teal", "emerald", "amber":
		default:
			return fmt.Errorf("app.json preset 无效: %q（可选 blue / teal / emerald / amber）", spec.Preset)
		}
	}
	seenNav := map[string]bool{}
	for _, n := range spec.Nav {
		id := strings.TrimSpace(n.ID)
		if id == "" || strings.TrimSpace(n.Label) == "" {
			return fmt.Errorf("app.json nav 项必须同时包含非空 id 与 label")
		}
		if seenNav[id] {
			return fmt.Errorf("app.json nav 存在重复 id: %q", id)
		}
		seenNav[id] = true
	}
	seenPerm := map[string]bool{}
	for _, p := range spec.Permissions {
		if err := validateDeskAppPermission(p); err != nil {
			return err
		}
		low := strings.ToLower(strings.TrimSpace(p))
		if seenPerm[low] {
			return fmt.Errorf("app.json permissions 存在重复声明: %q", p)
		}
		seenPerm[low] = true
	}
	seenAct := map[string]bool{}
	for _, sa := range spec.ScheduleActions {
		act := strings.TrimSpace(sa.Action)
		if act == "" {
			return fmt.Errorf("app.json schedule_actions 包含空的 action")
		}
		if seenAct[act] {
			return fmt.Errorf("app.json schedule_actions 存在重复 action: %q", act)
		}
		seenAct[act] = true
		if err := validateDeskAppScheduleExpr(sa.DefaultCron); err != nil {
			return err
		}
	}
	jsPath := filepath.Join(dir, "main.js")
	if rawJS, jsErr := os.ReadFile(jsPath); jsErr == nil {
		if err := validateDeskAppJS(rawJS); err != nil {
			return err
		}
	} else if os.IsNotExist(jsErr) {
		fmt.Println("! 提示：未发现 main.js（将仅以 app.json 静态页面模式运行）")
	}
	return nil
}

func validateDeskAppJS(raw []byte) error {
	src := strings.TrimSpace(string(raw))
	if src == "" {
		return nil
	}
	// Lightweight lexer-level delimiter check to catch truncated/broken JS before upload.
	var stack []rune
	inStr := rune(0)
	escaped := false
	inLineComment := false
	inBlockComment := false
	runes := []rune(src)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		next := rune(0)
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && next == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inStr != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == inStr {
				inStr = 0
			}
			continue
		}
		if ch == '/' && next == '/' {
			inLineComment = true
			i++
			continue
		}
		if ch == '/' && next == '*' {
			inBlockComment = true
			i++
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			inStr = ch
			continue
		}
		// Skip simple JS regex literals (e.g. /[}\]]/ or /\//) after token boundaries to avoid false positives.
		if ch == '/' && next != '/' && next != '*' && next != 0 {
			prev := rune(0)
			for j := i - 1; j >= 0; j-- {
				if runes[j] != ' ' && runes[j] != '\t' && runes[j] != '\r' && runes[j] != '\n' {
					prev = runes[j]
					break
				}
			}
			if prev == 0 || strings.ContainsRune("=(,[!:?;{&|+-*%~^", prev) {
				inClass := false
				k := i + 1
				foundEnd := false
				for ; k < len(runes); k++ {
					rc := runes[k]
					if rc == '\n' {
						break
					}
					if rc == '\\' {
						k++
						continue
					}
					if rc == '[' {
						inClass = true
					} else if rc == ']' {
						inClass = false
					} else if rc == '/' && !inClass {
						foundEnd = true
						break
					}
				}
				if foundEnd {
					i = k
					continue
				}
			}
		}
		switch ch {
		case '(', '{', '[':
			stack = append(stack, ch)
		case ')', '}', ']':
			if len(stack) == 0 {
				return fmt.Errorf("main.js 语法检查未通过：存在多余的闭合符号 %q", ch)
			}
			top := stack[len(stack)-1]
			if (ch == ')' && top != '(') || (ch == '}' && top != '{') || (ch == ']' && top != '[') {
				return fmt.Errorf("main.js 语法检查未通过：括号不匹配 %q / %q", top, ch)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if inStr != 0 {
		return fmt.Errorf("main.js 语法检查未通过：字符串引号未闭合")
	}
	if inBlockComment {
		return fmt.Errorf("main.js 语法检查未通过：块注释未闭合")
	}
	if len(stack) > 0 {
		return fmt.Errorf("main.js 语法检查未通过：存在未闭合的 %q", stack[len(stack)-1])
	}
	return nil
}

func buildDeskAppProject(dir, distDir string, m *manifest.Manifest) (*buildResult, error) {
	if err := validateDeskAppBundle(dir, m); err != nil {
		return nil, err
	}

	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if slashRel == "." {
			return nil
		}
		base := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(base, ".") || base == "node_modules" || (base == "dist" && filepath.Clean(p) == filepath.Clean(distDir)) {
				return filepath.SkipDir
			}
			return nil
		}
		low := strings.ToLower(base)
		// Strictly exclude tool manifests, docs, hidden/secret files, keys, logs, backups, and symlinks.
		if strings.HasPrefix(base, ".") || base == manifest.FileName || base == "AGENTS.md" ||
			low == "credentials.json" || strings.HasSuffix(low, ".key") || strings.HasSuffix(low, ".pem") ||
			strings.HasSuffix(low, ".log") || strings.HasSuffix(low, ".bak") || strings.HasSuffix(low, ".tmp") ||
			strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".zip") {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("安全拦截：deskapp 项目不允许包含符号链接 %s", slashRel)
		}
		files = append(files, slashRel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("deskapp 项目目录为空")
	}

	zipName := fmt.Sprintf("%s-%s.deskapp.zip", m.ID, m.Version)
	zipPath := filepath.Join(distDir, zipName)
	if err := zipFileList(dir, files, zipPath); err != nil {
		return nil, fmt.Errorf("打包 deskapp zip 失败: %w", err)
	}
	rawSHA, err := fileSHA256(zipPath)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(zipPath)
	if err != nil {
		return nil, err
	}
	return &buildResult{
		UploadFile:       zipPath,
		OriginalFilename: zipName,
		PackageType:      "deskapp",
		Compressed:       "",
		Entry:            "app.json",
		RawSHA256:        rawSHA,
		UploadSize:       fi.Size(),
	}, nil
}

func buildGenericProject(dir, distDir string, m *manifest.Manifest) (*buildResult, error) {
	artPath := strings.TrimSpace(m.Artifact)
	if artPath == "" {
		return nil, fmt.Errorf("generic 类型项目需在 toolhub.json 中配置 artifact 路径")
	}
	if !filepath.IsAbs(artPath) {
		artPath = filepath.Join(dir, filepath.FromSlash(artPath))
	}
	st, err := os.Stat(artPath)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("找不到 artifact 文件: %s", artPath)
	}
	low := strings.ToLower(artPath)
	if strings.HasSuffix(low, ".exe") {
		rawSHA, err := fileSHA256(artPath)
		if err != nil {
			return nil, err
		}
		gzName := fmt.Sprintf("%s-%s.exe.gz", m.ID, m.Version)
		gzPath := filepath.Join(distDir, gzName)
		gzSize, err := gzipFile(artPath, gzPath)
		if err != nil {
			return nil, err
		}
		entry := strings.TrimSpace(m.Entry)
		if entry == "" {
			entry = filepath.Base(artPath)
		}
		return &buildResult{
			UploadFile:       gzPath,
			OriginalFilename: gzName,
			PackageType:      "exe",
			Compressed:       "gzip",
			Entry:            entry,
			RawSHA256:        rawSHA,
			UploadSize:       gzSize,
		}, nil
	}
	rawSHA, err := fileSHA256(artPath)
	if err != nil {
		return nil, err
	}
	pkgType := "zip"
	if strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") {
		pkgType = "web"
	}
	return &buildResult{
		UploadFile:       artPath,
		OriginalFilename: filepath.Base(artPath),
		PackageType:      pkgType,
		Compressed:       "",
		Entry:            strings.TrimSpace(m.Entry),
		RawSHA256:        rawSHA,
		UploadSize:       st.Size(),
	}, nil
}

func gzipFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	gz, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		out.Close()
		return 0, err
	}
	if _, err := io.Copy(gz, in); err != nil {
		gz.Close()
		out.Close()
		return 0, err
	}
	if err := gz.Close(); err != nil {
		out.Close()
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func zipFileList(rootDir string, relFiles []string, dstZip string, executables ...string) error {
	out, err := os.Create(dstZip)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			_ = os.Remove(dstZip)
		}
	}()
	zw := zip.NewWriter(out)
	for _, rel := range relFiles {
		srcPath := filepath.Join(rootDir, filepath.FromSlash(rel))
		info, err := os.Lstat(srcPath)
		if err != nil {
			zw.Close()
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			zw.Close()
			return fmt.Errorf("安全拦截：拒绝打包符号链接 %s", rel)
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			zw.Close()
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		for _, executable := range executables {
			if rel == executable {
				hdr.SetMode(info.Mode() | 0o111)
			}
		}
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			zw.Close()
			return err
		}
		f, err := os.Open(srcPath)
		if err != nil {
			zw.Close()
			return err
		}
		_, cpErr := io.Copy(w, f)
		f.Close()
		if cpErr != nil {
			zw.Close()
			return cpErr
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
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

func detectGitCommit(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "dev"
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "dev"
	}
	return s
}

func escapeLD(s string) string {
	return strings.ReplaceAll(s, "'", "")
}
