package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/aq99198/ToolHub-sdk/bindiff"
	"github.com/aq99198/ToolHub-sdk/buildinfo"
	"github.com/aq99198/ToolHub-sdk/client"
	"github.com/aq99198/ToolHub-sdk/credentials"
	"github.com/aq99198/ToolHub-sdk/manifest"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}
	sub := strings.ToLower(strings.TrimSpace(os.Args[1]))
	args := os.Args[2:]

	var err error
	switch sub {
	case "install":
		err = runInstall(args)
	case "skills":
		err = runSkills(args)
	case "init":
		err = runInit(args)
	case "auth", "login":
		err = runAuth(args)
	case "whoami":
		err = runWhoami(args)
	case "list":
		err = runList(args)
	case "dev":
		err = runDev(args)
	case "sdk":
		err = runSDK(args)
	case "check":
		err = runCheck(args)
	case "build":
		err = runBuild(args)
	case "package":
		err = runPackage(args)
	case "update-local":
		err = runLocalUpdate(args)
	case "release":
		err = runRelease(args)
	case "serve":
		err = runServe(args)
	case "publish":
		err = runPublish(args)
	case "deploy-token":
		err = runDeployToken(args)
	case "version", "-version", "--version", "-v":
		version := strings.TrimPrefix(defaultSDKVersion(), "v")
		if v := releasedSDKVersion(); v != "" {
			version = strings.TrimPrefix(v, "v")
		}
		fmt.Print(buildinfo.Current("thdev", "ToolHub 开发者脚手架", version).FormatText())
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`thdev - ToolHub 开发者脚手架 CLI

用法:
  thdev install   安装当前发行版 CLI，并同步当前开发项目的 Skill
  thdev update-local  从 Windows 单飞 ZIP 更新已关闭的本机程序
  thdev skills sync  同步项目目录下的 ToolHub 开发 Skill
  thdev init      初始化新工具项目（支持 deskapp / go-native / go-web / web）
  thdev auth      配置或查看本机开发者授权码（也可在 PC 端一键写入）
  thdev whoami    验证授权码并查看当前开发者身份与审核策略
  thdev list      查看我有权维护的云端工具与当前版本
  thdev dev       启动本地开发调试服务
  thdev sdk upgrade  将项目依赖升级到本版 CLI 对应的 SDK 发行版本
  thdev check     发版前体检（校验 toolhub.json 与云端版本递增）
  thdev build     编译打包工具（Go 自动注入 PE 版本号与 gzip 压缩；Web 自动打包）
  thdev package   按清单校验并组装现成的二进制和运行时文件
  thdev release   构建并生成带 THDIFF01 二进制差分补丁的静态更新源 (latest.json)
  thdev serve     启动本地/局域网静态更新源 HTTP 服务
  thdev publish       一键校验、构建并流式发布到云端（自动附带二进制差分补丁）
  thdev deploy-token  签发单工具只读独立更新令牌 (thdep_...)
  thdev version       查看脚手架版本信息
`)
}

func promptLine(r *bufio.Reader, label, def string) string {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := r.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	profile := fs.String("profile", credentials.DefaultProfile, "Core 下载使用的开发者配置档")
	typ := fs.String("type", "", "项目形态: deskapp | go-native | go-web | web")
	id := fs.String("id", "", "工具唯一 ID（小写字母/数字/连字符，如 uart-sniffer）")
	name := fs.String("name", "", "工具显示名称")
	category := fs.String("category", "通用工具", "工具分类")
	summary := fs.String("summary", "", "一句话功能简介")
	author := fs.String("author", "", "作者署名")
	platforms := fs.String("platforms", "", "目标支持端（逗号分隔，如 windows/amd64,darwin/arm64,linux/amd64；deskapp/web 默认 any）")
	dir := fs.String("dir", "", "输出目录（默认使用工具 ID）")
	force := fs.Bool("force", false, "允许覆盖非空目标目录中已有文件")
	_ = fs.Parse(args)

	reader := bufio.NewReader(os.Stdin)
	if strings.TrimSpace(*typ) == "" {
		*typ = promptLine(reader, "项目形态 (deskapp / go-native / go-web / web)", "deskapp")
	}
	if strings.TrimSpace(*id) == "" {
		*id = promptLine(reader, "工具 ID (小写字母/数字/连字符)", "my-tool")
	}
	if strings.TrimSpace(*name) == "" {
		*name = promptLine(reader, "工具名称", *id)
	}
	if strings.TrimSpace(*summary) == "" {
		*summary = "基于 ToolHub SDK 开发的上位机工具"
	}

	var platList []string
	if strings.TrimSpace(*platforms) != "" {
		for _, item := range strings.Split(*platforms, ",") {
			if p := strings.TrimSpace(item); p != "" {
				platList = append(platList, p)
			}
		}
	}

	m := &manifest.Manifest{
		Schema:    1,
		Type:      *typ,
		ID:        *id,
		Name:      *name,
		Version:   "0.1.0",
		Category:  *category,
		Summary:   *summary,
		Changelog: "初始版本",
		Author:    *author,
		Platforms: platList,
	}
	m.Normalize()
	if err := m.Validate(); err != nil {
		return err
	}

	outDir := strings.TrimSpace(*dir)
	if outDir == "" {
		outDir = m.ID
	}
	if m.Type == "go-web" || m.Type == "go-native" {
		if _, err := hostCore(*profile); err != nil {
			return err
		}
	}
	if !*force {
		if entries, rErr := os.ReadDir(outDir); rErr == nil && len(entries) > 0 {
			return fmt.Errorf("目标目录 %s 非空，为防止覆盖已有文件已中止（如需强制覆盖请传 --force）", outDir)
		}
	}
	if err := scaffoldProject(outDir, m); err != nil {
		return err
	}

	fmt.Printf("\n已创建 %s 项目: %s\n", m.Type, outDir)
	if err := syncProjectSkill(outDir); err != nil {
		return err
	}
	fmt.Println("下一步：")
	fmt.Printf("  cd %s\n", outDir)
	if m.Type == "go-web" || m.Type == "go-native" {
		fmt.Println("  go mod tidy")
	}
	fmt.Println("  thdev dev       # 本地调试")
	fmt.Println("  thdev publish   # 编译并发布到云端")
	return nil
}

func runAuth(args []string) error {
	fs := flag.NewFlagSet("auth", flag.ExitOnError)
	gateway := fs.String("gateway", "", "云端网关地址（如 https://your-hub.example.com）")
	token := fs.String("token", "", "在 PC 端开发者模式申请的授权码（thdev_xxx）")
	profile := fs.String("profile", credentials.DefaultProfile, "凭证配置档名称")
	clear := fs.Bool("clear", false, "清除本机保存的授权码")
	_ = fs.Parse(args)

	credPath, err := credentials.DefaultPath()
	if err != nil {
		return err
	}

	if *clear {
		if err := credentials.DeleteProfile(credPath, *profile); err != nil {
			return err
		}
		fmt.Printf("已清除配置档 %q 的授权码 (%s)\n", *profile, credPath)
		return nil
	}

	if strings.TrimSpace(*gateway) == "" && strings.TrimSpace(*token) == "" {
		p, src, err := credentials.Resolve(*profile, "", "")
		if err != nil {
			return err
		}
		masked := p.Token
		if len(masked) > 12 {
			masked = masked[:12] + "..."
		}
		fmt.Printf("配置来源: %s (%s)\n", src, credPath)
		fmt.Printf("网关地址: %s\n", p.GatewayURL)
		fmt.Printf("授权码:   %s\n", masked)
		return nil
	}

	if strings.TrimSpace(*gateway) == "" || strings.TrimSpace(*token) == "" {
		return fmt.Errorf("请同时提供 --gateway 与 --token")
	}
	if !strings.HasPrefix(strings.TrimSpace(*token), "thdev_") {
		return fmt.Errorf("授权码格式无效：需以 thdev_ 开头")
	}

	// Verify token before saving
	cli := client.New(*gateway, *token)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	who, err := cli.Whoami(ctx)
	if err != nil {
		return fmt.Errorf("授权码校验失败: %w", err)
	}

	if err := credentials.SaveProfile(credPath, *profile, credentials.Profile{
		GatewayURL: *gateway,
		Token:      *token,
	}); err != nil {
		return err
	}
	fmt.Printf("授权码已验证并保存至 %s\n", credPath)
	fmt.Printf("当前开发者: %s (%s) · Token: %s\n", who.User.DisplayName, who.User.Username, who.Token.Name)
	return nil
}

func resolveClient(profile, gateway, token string) (*client.Client, credentials.Profile, error) {
	p, _, err := credentials.Resolve(profile, gateway, token)
	if err != nil {
		return nil, p, err
	}
	return client.New(p.GatewayURL, p.Token), p, nil
}

func runWhoami(args []string) error {
	fs := flag.NewFlagSet("whoami", flag.ExitOnError)
	profile := fs.String("profile", credentials.DefaultProfile, "凭证配置档")
	gateway := fs.String("gateway", "", "覆盖网关地址")
	token := fs.String("token", "", "覆盖授权码")
	_ = fs.Parse(args)

	cli, p, err := resolveClient(*profile, *gateway, *token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	who, err := cli.Whoami(ctx)
	if err != nil {
		return err
	}

	mode := "免审直发（默认自动通过）"
	if !who.Policy.AutoApprovePublish {
		mode = "人工审批（提交后等待管理员通过）"
	}
	fmt.Printf("网关地址: %s\n", p.GatewayURL)
	fmt.Printf("开发者:   %s (%s)\n", who.User.DisplayName, who.User.Username)
	fmt.Printf("授权码:   %s (%s)\n", who.Token.Name, who.Token.Prefix)
	if who.Token.ExpiresAt != "" {
		fmt.Printf("到期时间: %s\n", who.Token.ExpiresAt)
	}
	fmt.Printf("发布策略: %s · 单包上限 %d MB\n", mode, who.Policy.MaxPackageMB)
	fmt.Printf("维护工具: %d 个\n", len(who.OwnedTools))
	return nil
}

func runList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	profile := fs.String("profile", credentials.DefaultProfile, "凭证配置档")
	gateway := fs.String("gateway", "", "覆盖网关地址")
	token := fs.String("token", "", "覆盖授权码")
	_ = fs.Parse(args)

	cli, _, err := resolveClient(*profile, *gateway, *token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tools, err := cli.ListTools(ctx)
	if err != nil {
		return err
	}
	if len(tools) == 0 {
		fmt.Println("当前账号名下尚未发布工具。")
		return nil
	}
	for _, t := range tools {
		fmt.Printf("%-24s  v%-10s  [%-4s]  %-10s  %s\n", t.ID, t.Version, t.PackageType, t.Role, t.Name)
	}
	return nil
}

func runDev(args []string) error {
	fs := flag.NewFlagSet("dev", flag.ExitOnError)
	profile := fs.String("profile", credentials.DefaultProfile, "Core 下载使用的开发者配置档")
	dir := fs.String("dir", ".", "项目目录")
	desktop := fs.Bool("desktop", false, "Go 项目启动桌面窗口（默认 -web 浏览器模式）")
	listen := fs.String("listen", "127.0.0.1:18088", "本地监听地址")
	noCore := fs.Bool("no-core", false, "本次使用项目原生硬件环境")
	noSDKUpgrade := fs.Bool("no-sdk-upgrade", false, "本次使用项目现有 SDK 依赖")
	fresh := fs.Bool("fresh", false, "deskapp 调试前清空临时 data-dir（重新测试授权弹窗）")
	blockedPerms := fs.String("blocked-perms", "", "deskapp 调试时模拟团队禁用权限列表（逗号分隔）")
	_ = fs.Parse(args)

	absDir, _ := filepath.Abs(*dir)
	m, err := manifest.Load(absDir)
	if err != nil {
		return err
	}

	if err := syncProjectSkill(absDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	switch m.Type {
	case "deskapp":
		hostBin := strings.TrimSpace(os.Getenv("AGENTHUB_BIN"))
		if hostBin == "" {
			if p, err := exec.LookPath("AgentHub.exe"); err == nil {
				hostBin = p
			} else if p, err := exec.LookPath("AgentHub"); err == nil {
				hostBin = p
			}
		}
		if hostBin == "" {
			home, _ := os.UserHomeDir()
			for _, cand := range []string{
				filepath.Join(home, "AppData", "Local", "Programs", "AgentHub", "AgentHub.exe"),
				filepath.Join(home, "AppData", "Local", "AgentHub", "AgentHub.exe"),
			} {
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					hostBin = cand
					break
				}
			}
		}
		if hostBin == "" {
			return fmt.Errorf("未找到 AgentHub 宿主程序，请设置 AGENTHUB_BIN=/path/to/AgentHub.exe 后重试 thdev dev")
		}
		tmpData := filepath.Join(os.TempDir(), "thdev-deskapp-dev-"+m.ID)
		if *fresh {
			_ = os.RemoveAll(tmpData)
		}
		_ = os.MkdirAll(tmpData, 0o755)
		cmd := exec.Command(hostBin, "--run-deskapp", "--dir", absDir, "--data-dir", tmpData, "--tool-id", m.ID)
		if bp := strings.TrimSpace(*blockedPerms); bp != "" {
			cmd.Env = append(os.Environ(), "AGENTHUB_BLOCKED_PERMS="+bp)
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		fmt.Printf("[%s v%s] 启动 deskapp 本地预览 (%s)...\n", m.Name, m.Version, hostBin)
		return cmd.Run()

	case "go-web", "go-native":
		if target := releasedSDKVersion(); target != "" && !*noSDKUpgrade {
			if message, err := upgradeSDK(absDir, m.Go.MainPkg, target); err != nil {
				fmt.Fprintf(os.Stderr, "SDK 未升级，继续使用现有依赖: %v\n", err)
			} else if message != "" {
				fmt.Println(message)
			}
		}
		goArgs := []string{"run", m.Go.MainPkg}
		if m.Type == "go-web" && !*desktop {
			goArgs = append(goArgs, "-web", "-listen", *listen)
		}
		cmd := exec.Command("go", goArgs...)
		cmd.Dir = absDir
		if !*noCore {
			env, stop, err := devCoreEnv(*profile)
			if err != nil {
				return err
			}
			defer stop()
			cmd.Env = env
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		return cmd.Run()

	case "web":
		root := filepath.Join(absDir, filepath.FromSlash(m.Web.Dir))
		entry := strings.TrimLeft(filepath.ToSlash(m.Web.Entry), "/")
		ln, err := net.Listen("tcp4", *listen)
		if err != nil {
			return err
		}
		if !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
			ln.Close()
			return fmt.Errorf("安全限制：仅允许监听 127.0.0.1 回环地址")
		}
		fsHandler := http.FileServer(http.Dir(root))
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			switch strings.ToLower(filepath.Ext(r.URL.Path)) {
			case ".js", ".mjs":
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			case ".css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			case ".html", ".htm":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			case ".wasm":
				w.Header().Set("Content-Type", "application/wasm")
			case ".svg":
				w.Header().Set("Content-Type", "image/svg+xml")
			}
			fsHandler.ServeHTTP(w, r)
		})
		srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		url := fmt.Sprintf("http://%s/%s", ln.Addr().String(), entry)
		fmt.Printf("[%s v%s] 本地 Web 调试地址 (W3C Secure Context): %s\n按 Ctrl+C 停止\n", m.Name, m.Version, url)
		go func() { _ = srv.Serve(ln) }()
		sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		<-sigCtx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)

	default:
		return fmt.Errorf("type=%s 暂不支持 thdev dev，请直接运行 thdev build / publish", m.Type)
	}
}

func runCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	dir := fs.String("dir", ".", "项目目录")
	profile := fs.String("profile", credentials.DefaultProfile, "凭证配置档")
	gateway := fs.String("gateway", "", "覆盖网关地址")
	token := fs.String("token", "", "覆盖授权码")
	offline := fs.Bool("offline", false, "仅校验本地清单，不联网核对版本")
	_ = fs.Parse(args)

	absDir, _ := filepath.Abs(*dir)
	m, err := manifest.Load(absDir)
	if err != nil {
		return err
	}
	fmt.Printf("✓ 清单校验通过: %s (%s) v%s [%s]\n", m.Name, m.ID, m.Version, m.Type)
	fmt.Printf("  目标平台: %s\n", strings.Join(m.Platforms, ", "))
	if m.Type == "deskapp" {
		if err := validateDeskAppBundle(absDir, m); err != nil {
			return err
		}
		fmt.Println("  deskapp 清单、权限与 JS 语法校验通过")
	}
	if effVis := m.EffectiveVisibility(); effVis != "" {
		fmt.Printf("  申报密级: %s\n", formatVisibilityLabel(effVis))
	}
	if m.RequireReview {
		fmt.Printf("  发布模式: 主动申请管理员人工审批\n")
	}

	if *offline {
		return nil
	}
	cli, _, err := resolveClient(*profile, *gateway, *token)
	if err != nil {
		fmt.Printf("! 跳过联网检查: %v\n", err)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tools, err := cli.ListTools(ctx)
	if err != nil {
		return fmt.Errorf("联网核对版本失败: %w", err)
	}
	for _, rt := range tools {
		if rt.ID == m.ID {
			cmp := manifest.CompareVersion(m.Version, rt.Version)
			if cmp <= 0 {
				return fmt.Errorf("本地版本 v%s 不高于云端当前版本 v%s，请先更新 toolhub.json 的 version", m.Version, rt.Version)
			}
			fmt.Printf("✓ 版本递增检查通过: 云端 v%s -> 本地 v%s\n", rt.Version, m.Version)
			return nil
		}
	}
	fmt.Printf("✓ 首次发布新工具: %s v%s\n", m.ID, m.Version)
	return nil
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	dir := fs.String("dir", ".", "项目目录")
	platform := fs.String("platform", "", "仅编译指定平台（需在 toolhub.json 的 platforms 声明内；留空编译全部声明端）")
	_ = fs.Parse(args)

	absDir, _ := filepath.Abs(*dir)
	m, err := manifest.Load(absDir)
	if err != nil {
		return err
	}
	results, err := buildProjectForPlatforms(absDir, m, *platform)
	if err != nil {
		return err
	}
	fmt.Printf("\n✓ 构建与规则检查全部通过（共 %d 个平台）\n", len(results))
	for _, res := range results {
		fmt.Printf("  [%s] %s (%.2f MB) · %s / %s · SHA256=%s...\n",
			res.TargetPlatform, res.UploadFile, float64(res.UploadSize)/1048576, res.PackageType, res.Entry, res.RawSHA256[:12])
	}
	return nil
}

func formatVisibilityLabel(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "confidential":
		return "高密级 (confidential)"
	case "public":
		return "公开 (public)"
	case "restricted":
		return "受限 (restricted)"
	default:
		return "默认 (由网关策略或既有设置决定)"
	}
}

func runPublish(args []string) error {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	dir := fs.String("dir", ".", "项目目录")
	profile := fs.String("profile", credentials.DefaultProfile, "凭证配置档")
	gateway := fs.String("gateway", "", "覆盖网关地址")
	token := fs.String("token", "", "覆盖授权码")
	changelog := fs.String("changelog", "", "覆盖本次发布的更新说明")
	visibility := fs.String("visibility", "", "指定工具密级 (restricted / confidential / public)")
	confidential := fs.Bool("confidential", false, "快捷标记为高密级工具（等同 --visibility confidential）")
	review := fs.Bool("review", false, "主动进入管理员人工审批队列并在审批时定级")
	platform := fs.String("platform", "", "仅发布指定平台（需在 toolhub.json 的 platforms 声明内；留空齐套发布全部声明端）")
	skipCheck := fs.Bool("skip-version-check", false, "跳过云端版本递增预检")
	_ = fs.Parse(args)

	absDir, _ := filepath.Abs(*dir)
	m, err := manifest.Load(absDir)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*changelog) != "" {
		m.Changelog = strings.TrimSpace(*changelog)
	}

	reqVis := m.EffectiveVisibility()
	if strings.TrimSpace(*visibility) != "" {
		v := strings.ToLower(strings.TrimSpace(*visibility))
		if !manifest.IsValidVisibility(v) {
			return fmt.Errorf("无效的 --visibility 参数 %q（可选: restricted / confidential / public）", *visibility)
		}
		reqVis = v
	}
	if *confidential {
		reqVis = "confidential"
	}
	reqReview := m.RequireReview || *review

	cli, p, err := resolveClient(*profile, *gateway, *token)
	if err != nil {
		return err
	}

	ctx := context.Background()
	if !*skipCheck {
		tools, err := cli.ListTools(ctx)
		if err != nil {
			return fmt.Errorf("授权码验证失败: %w", err)
		}
		for _, rt := range tools {
			if rt.ID == m.ID && manifest.CompareVersion(m.Version, rt.Version) <= 0 {
				return fmt.Errorf("本地版本 v%s 不高于云端当前版本 v%s（如确需覆盖请传 --skip-version-check）", m.Version, rt.Version)
			}
		}
	}

	// Build and rule-check ALL target platforms BEFORE uploading any artifact (fail-fast atomic pre-flight)
	results, err := buildProjectForPlatforms(absDir, m, *platform)
	if err != nil {
		return err
	}

	fmt.Printf("正在发布 %s (%s) v%s 至 %s（共 %d 个目标平台: %s）...\n",
		m.Name, m.ID, m.Version, p.GatewayURL, len(results), strings.Join(m.Platforms, ", "))
	if reqVis != "" {
		fmt.Printf("  申报密级: %s\n", formatVisibilityLabel(reqVis))
	}
	if reqReview {
		fmt.Printf("  发布模式: 主动送审（等待管理员审批并定级）\n")
	}

	homeDir, _ := os.UserHomeDir()
	for idx, res := range results {
		fmt.Printf("\n[%d/%d] 上报平台 %s (%s, %.2f MB)...\n",
			idx+1, len(results), res.TargetPlatform, res.OriginalFilename, float64(res.UploadSize)/1048576)

		platSlug := strings.ReplaceAll(res.TargetPlatform, "/", "-")
		isZipPkg := res.PackageType == "zip" || res.PackageType == "deskapp" || (res.PackageType == "web" && strings.HasSuffix(strings.ToLower(res.OriginalFilename), ".zip"))
		isBinPkg := res.PackageType == "exe" || res.PackageType == "bin"
		rawCacheDir := ""
		curRawPath := ""
		if homeDir != "" && (isBinPkg || isZipPkg) {
			rawCacheDir = filepath.Join(homeDir, ".toolhub", "raw-cache", m.ID, platSlug)
			if err := os.MkdirAll(rawCacheDir, 0o755); err == nil {
				ext := ".bin"
				if isZipPkg {
					ext = ".zip"
				}
				curRawPath = filepath.Join(rawCacheDir, strings.ToLower(res.RawSHA256)+ext)
				_, _ = ensureRawCached(res.UploadFile, res.Compressed == "gzip", curRawPath)
			}
		}

		var uploadedPatchDesc string
		buildPatch := func(prevVer, prevSHA string) (string, func(), error) {
			if curRawPath == "" || prevSHA == "" {
				return "", nil, nil
			}
			prevSHA = strings.ToLower(strings.TrimSpace(prevSHA))
			var prevRawPath string
			if isZipPkg {
				prevRawPath = findCachedPrevZip(rawCacheDir, absDir, m.ID, prevVer, platSlug, prevSHA)
			} else {
				candidates := []string{
					filepath.Join(rawCacheDir, prevSHA+".bin"),
					filepath.Join(absDir, "release-feed", ".raw-cache", platSlug, prevSHA+".bin"),
				}
				for _, cand := range candidates {
					if fi, err := os.Stat(cand); err == nil && fi.Size() > 0 {
						prevRawPath = cand
						break
					}
				}
			}
			if prevRawPath == "" {
				return "", nil, nil
			}
			tmpPatch := filepath.Join(os.TempDir(), fmt.Sprintf("thdev-patch-%s-%d.patch", m.ID, time.Now().UnixNano()))
			var patchBytes int64
			var err error
			if isZipPkg {
				patchBytes, err = bindiff.DiffZip(prevRawPath, curRawPath, tmpPatch, res.Entry)
			} else {
				patchBytes, err = bindiff.DiffFile(prevRawPath, curRawPath, tmpPatch)
			}
			if err != nil {
				_ = os.Remove(tmpPatch)
				return "", nil, err
			}
			if res.UploadSize > 0 && patchBytes >= res.UploadSize*75/100 {
				_ = os.Remove(tmpPatch)
				return "", nil, nil
			}
			ratio := 0.0
			if res.UploadSize > 0 {
				ratio = float64(patchBytes) * 100.0 / float64(res.UploadSize)
			}
			kindNote := ""
			if isZipPkg {
				kindNote = "，目录文件级差分"
			}
			uploadedPatchDesc = fmt.Sprintf("v%s -> v%s (%.1f KB，仅为全量包的 %.1f%%%s)", prevVer, m.Version, float64(patchBytes)/1024.0, ratio, kindNote)
			return tmpPatch, func() { _ = os.Remove(tmpPatch) }, nil
		}

		lastPct := -1
		commitResp, err := cli.PublishWithPatch(ctx, client.PrepareRequest{
			ID:                m.ID,
			Name:              m.Name,
			Version:           m.Version,
			Category:          m.Category,
			Tags:              m.Tags,
			Summary:           m.Summary,
			Notes:             m.Notes,
			Changelog:         m.Changelog,
			Author:            m.Author,
			Visibility:        reqVis,
			RequireReview:     reqReview,
			PackageType:       res.PackageType,
			Compressed:        res.Compressed,
			Entry:             res.Entry,
			TargetPlatform:    res.TargetPlatform,
			DeclaredPlatforms: m.Platforms,
			RunAsAdmin:        m.Window.RunAsAdmin,
			RequiredRuntimes:  m.RequiredRuntimes,
			OriginalFilename:  res.OriginalFilename,
			RawSHA256:         res.RawSHA256,
		}, res.UploadFile, buildPatch, func(sent, total int64) {
			if total <= 0 {
				return
			}
			pct := int(sent * 100 / total)
			if pct != lastPct && (pct%10 == 0 || pct == 100) {
				lastPct = pct
				fmt.Printf("\r上传进度: %d%% (%.2f / %.2f MB)", pct, float64(sent)/1048576, float64(total)/1048576)
			}
		})
		fmt.Println()
		if err != nil {
			return fmt.Errorf("平台 [%s] 上报失败: %w", res.TargetPlatform, err)
		}
		if uploadedPatchDesc != "" {
			fmt.Printf("  差分补丁已同步至云端: %s\n", uploadedPatchDesc)
		}

		visInfo := ""
		if commitResp.Visibility != "" {
			visInfo = "，密级: " + formatVisibilityLabel(commitResp.Visibility)
		}
		if commitResp.Status == "approved" {
			fmt.Printf("✓ [%s] 发布成功（已自动审批上线%s）！工单: %s\n", res.TargetPlatform, visInfo, commitResp.SubmissionID)
		} else {
			fmt.Printf("⏳ [%s] 已上传并进入管理员审批队列（%s）！工单: %s\n", res.TargetPlatform, strings.TrimPrefix(visInfo, "，"), commitResp.SubmissionID)
		}
		if commitResp.Message != "" {
			fmt.Println(" ", commitResp.Message)
		}
	}
	return nil
}

func runDeployToken(args []string) error {
	fs := flag.NewFlagSet("deploy-token", flag.ExitOnError)
	dir := fs.String("dir", ".", "项目目录（默认从 toolhub.json 读取工具 ID）")
	toolID := fs.String("id", "", "指定工具 ID（覆盖 toolhub.json）")
	name := fs.String("name", "产线独立更新令牌", "令牌备注名称")
	days := fs.Int("days", 0, "有效天数（0 表示永久有效，随时可吊销）")
	profile := fs.String("profile", "", "使用指定配置档")
	_ = fs.Parse(args)

	tid := strings.TrimSpace(*toolID)
	if tid == "" {
		m, err := manifest.Load(*dir)
		if err != nil {
			return err
		}
		tid = m.ID
	}

	cli, p, err := resolveClient(*profile, "", "")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	resp, err := cli.CreateDeployToken(ctx, tid, *name, *days)
	if err != nil {
		return err
	}
	fmt.Printf("✓ 已为工具 %s 签发只读独立更新令牌（仅显示一次，请妥善保存）:\n", tid)
	fmt.Printf("  更新服务器: %s\n", p.GatewayURL)
	fmt.Printf("  Deploy Token: %s\n", resp.Token)
	return nil
}

// findCachedPrevZip locates the previous release's full ZIP matching prevSHA so thdev publish
// can generate a THZDIFF1 directory delta patch. It checks ~/.toolhub/raw-cache first, then
// inspects sibling packaged dist directories (e.g. dist/<id>-<prevVer>-<plat>/*.zip).
func findCachedPrevZip(rawCacheDir, absDir, toolID, prevVer, platSlug, prevSHA string) string {
	prevSHA = strings.ToLower(strings.TrimSpace(prevSHA))
	if prevSHA == "" {
		return ""
	}
	if rawCacheDir != "" {
		cached := filepath.Join(rawCacheDir, prevSHA+".zip")
		if fi, err := os.Stat(cached); err == nil && fi.Size() > 0 {
			return cached
		}
	}
	candidates := make([]string, 0, 6)
	if prevVer != "" {
		stem := fmt.Sprintf("%s-%s-%s", toolID, prevVer, platSlug)
		candidates = append(candidates,
			filepath.Join(filepath.Dir(absDir), stem, stem+".zip"),
			filepath.Join(absDir, "dist", stem, stem+".zip"),
			filepath.Join(absDir, "dist", fmt.Sprintf("%s-%s.deskapp.zip", toolID, prevVer)),
		)
	}
	for _, base := range []string{filepath.Dir(absDir), filepath.Join(absDir, "dist")} {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		prefix := toolID + "-"
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
				cand := filepath.Join(base, e.Name(), e.Name()+".zip")
				if fi, err := os.Stat(cand); err == nil && fi.Size() > 0 {
					candidates = append(candidates, cand)
				}
			} else if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(strings.ToLower(e.Name()), ".deskapp.zip") {
				candidates = append(candidates, filepath.Join(base, e.Name()))
			}
		}
	}
	seen := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		clean := filepath.Clean(cand)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if fi, err := os.Stat(clean); err != nil || fi.Size() == 0 {
			continue
		}
		// Fast check via adjacent .sha256 sidecar first
		if rawSidecar, err := os.ReadFile(clean + ".sha256"); err == nil {
			fields := strings.Fields(string(rawSidecar))
			if len(fields) > 0 && strings.EqualFold(fields[0], prevSHA) {
				if actual, err := fileSHA256(clean); err == nil && strings.EqualFold(actual, prevSHA) {
					return clean
				}
			}
			continue
		}
		if actual, err := fileSHA256(clean); err == nil && strings.EqualFold(actual, prevSHA) {
			return clean
		}
	}
	return ""
}
