package applet

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/aq99198/ToolHub-sdk/buildinfo"
	"github.com/aq99198/ToolHub-sdk/bundleupdate"
	"github.com/aq99198/ToolHub-sdk/hostapi"
	"github.com/aq99198/ToolHub-sdk/updater"
)

// Meta describes a ToolHub applet (window defaults, UI card metadata, and runtime dependencies).
type Meta struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Category         string   `json:"category,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Summary          string   `json:"summary,omitempty"`
	Notes            string   `json:"notes,omitempty"`
	Author           string   `json:"author,omitempty"`
	Changelog        string   `json:"changelog,omitempty"`
	Mode             string   `json:"mode,omitempty"` // "web" or "native"
	Width            int      `json:"width,omitempty"`
	Height           int      `json:"height,omitempty"`
	MinWidth         int      `json:"min_width,omitempty"`
	MinHeight        int      `json:"min_height,omitempty"`
	BackgroundColor  string   `json:"background_color,omitempty"`
	TitleBarStyle    string   `json:"titlebar_style,omitempty"`  // "default" | "hidden" | "hiddenInset"
	TitleBarHeight   int      `json:"titlebar_height,omitempty"` // custom integrated titlebar height in DIPs (e.g. 52)
	RunAsAdmin       bool     `json:"run_as_admin,omitempty"`
	SingleInstance   bool     `json:"single_instance,omitempty"`
	RequiredRuntimes []string `json:"required_runtimes,omitempty"`
}

// Normalized fills in sensible default window geometry, category, and version values.
func (m Meta) Normalized() Meta {
	if m.Category == "" {
		m.Category = "通用工具"
	}
	if m.Version == "" {
		m.Version = "0.1.0"
	}
	if m.Width <= 0 {
		m.Width = 1040
	}
	if m.Height <= 0 {
		m.Height = 720
	}
	if m.MinWidth <= 0 {
		m.MinWidth = 760
	}
	if m.MinHeight <= 0 {
		m.MinHeight = 560
	}
	return m
}

// Applet is the base contract implemented by every Go+MyGo tool built with ToolHub SDK.
type Applet interface {
	Meta() Meta
	Init(ctx *Context) error
	Close() error
}

// WebApplet renders its UI using embedded HTML/CSS/JS served over the SDK's
// secure loopback HTTP server inside MyGo WebView2 (and supports -web browser mode).
type WebApplet interface {
	Applet
	Assets() fs.FS
	RegisterRoutes(mux *http.ServeMux)
}

// HandlerProvider is an optional interface for web applets that need full control
// over their HTTP handler (e.g., custom CSRF/CSP/SSE handling).
type HandlerProvider interface {
	Applet
	HTTPHandler(origin string) (http.Handler, error)
}

// WindowCustomizer allows an applet to customize its MyGo window (e.g., download dialogs or OnClose guards).
type WindowCustomizer interface {
	ConfigureWindow(w *mygo.Window)
}

// NativeApplet renders its UI directly on the GPU using github.com/egoist/mygo/ui.
type NativeApplet interface {
	Applet
	View(c *ui.Context)
}

// Context provides host capabilities and an isolated DataDir to the applet.
type Context struct {
	AppletID    string
	DataDir     string
	Standalone  bool
	CatalogURL  string
	PublicKey   string
	BaseURL     string
	Host        *hostapi.Client
	Updater     *updater.Manager
	localBundle *localBundleUpdate

	mu        sync.RWMutex
	win       *mygo.Window
	statusFn  func(msg string, isErr bool)
	logLogger *log.Logger
}

func NewContext(id, dataDir string, standalone bool) *Context {
	_ = os.MkdirAll(dataDir, 0o755)
	return &Context{
		AppletID:   id,
		DataDir:    dataDir,
		Standalone: standalone,
		Host: hostapi.FromEnv(
			hostapi.WithAppID(id),
			hostapi.WithFallbackDataDir(dataDir),
		),
		logLogger: log.New(os.Stderr, fmt.Sprintf("[%s] ", id), log.LstdFlags),
	}
}

func (c *Context) AttachWindow(w *mygo.Window) {
	c.mu.Lock()
	c.win = w
	c.mu.Unlock()
}

func (c *Context) SetStatusHandler(fn func(msg string, isErr bool)) {
	c.mu.Lock()
	c.statusFn = fn
	c.mu.Unlock()
}

// UpdateUI safely schedules a state mutation and redraw on the MyGo UI thread.
func (c *Context) UpdateUI(fn func()) {
	c.mu.RLock()
	w := c.win
	c.mu.RUnlock()
	if w != nil {
		w.Update(fn)
		return
	}
	fn()
}

func (c *Context) Notify(msg string, isErr bool) {
	c.mu.RLock()
	fn := c.statusFn
	c.mu.RUnlock()
	if fn != nil {
		fn(msg, isErr)
		return
	}
	if isErr {
		c.logLogger.Printf("ERROR: %s", msg)
	} else {
		c.logLogger.Printf("%s", msg)
	}
}

func (c *Context) Logf(format string, args ...any) {
	c.logLogger.Printf(format, args...)
}

func (c *Context) OpenPath(path string) error {
	return mygo.Shell.OpenPath(path)
}

func (c *Context) SaveJSON(filename string, v any) error {
	if err := os.MkdirAll(c.DataDir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(c.DataDir, filename)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (c *Context) LoadJSON(filename string, dst any) error {
	p := filepath.Join(c.DataDir, filename)
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// ResolveDataDir determines the writable persistent data directory for an applet:
//  1. Explicit -data CLI flag
//  2. TOOLHUB_DATA_DIR environment variable (set by ToolHub host outside the app install dir)
//  3. Portable fallback <exeDir>/data/<appID>
//
// When switching to an empty TOOLHUB_DATA_DIR for the first time, existing files under
// <exeDir>/data/<appID> are migrated automatically so updates never lose user data.
func ResolveDataDir(flagDir, appID, exePath string) string {
	if d := strings.TrimSpace(flagDir); d != "" {
		return d
	}
	legacy := filepath.Join(filepath.Dir(exePath), "data", appID)
	if envDir := strings.TrimSpace(os.Getenv("TOOLHUB_DATA_DIR")); envDir != "" {
		migrateLegacyDataDirIfEmpty(legacy, envDir)
		return envDir
	}
	return legacy
}

func migrateLegacyDataDirIfEmpty(legacyDir, targetDir string) {
	if strings.EqualFold(filepath.Clean(legacyDir), filepath.Clean(targetDir)) {
		return
	}
	legacyEntries, err := os.ReadDir(legacyDir)
	if err != nil || len(legacyEntries) == 0 {
		return
	}
	if targetEntries, err := os.ReadDir(targetDir); err == nil && len(targetEntries) > 0 {
		return
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return
	}
	for _, entry := range legacyEntries {
		src := filepath.Join(legacyDir, entry.Name())
		dst := filepath.Join(targetDir, entry.Name())
		if err := os.Rename(src, dst); err != nil {
			_ = copyEntryRecursive(src, dst)
		}
	}
}

func copyEntryRecursive(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyEntryRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

type StandaloneOptions struct {
	Version        string
	IconPNG        []byte
	TitleBarStyle  string
	TitleBarHeight int
	// Updater configures standalone self-update (optional; even when nil, an updater manager
	// backed by sidecar update.json is mounted at /_framework/update/*).
	Updater *updater.Config
}

// RunStandalone launches a single Applet as an independent Windows executable.
// Automatically provides:
//   - -version / -json flags (works even with -H=windowsgui)
//   - -web / -listen / -data CLI flags for browser debugging
//   - Single-instance lock + second-instance window focus
//   - Secure 127.0.0.1 loopback HTTP server with /_framework/theme.css, /_framework/info, /_framework/update/*
func RunStandalone(app Applet, opts StandaloneOptions) error {
	if handled, err := bundleupdate.HandleStartup(); handled || err != nil {
		return err
	}
	meta := app.Meta().Normalized()
	if opts.Version != "" {
		meta.Version = opts.Version
	} else if buildinfo.Version != "" && buildinfo.Version != "0.1.0" {
		meta.Version = buildinfo.Version
	}
	if buildinfo.HandleVersionFlag(meta.ID, meta.Name, meta.Version) {
		return nil
	}

	// Wait for previous instance exit during self-update and clean up leftover *.old binaries.
	updater.HandleStartupLifecycle()

	webMode := flag.Bool("web", false, "仅启动本机浏览器调试服务（不弹桌面窗口）")
	listenAddr := flag.String("listen", "127.0.0.1:0", "Web 模式监听地址（仅允许回环地址）")
	dataFlag := flag.String("data", "", "本地数据目录（默认在程序同级 data/<id>）")
	flag.Parse()

	exePath, _ := os.Executable()
	dataDir := ResolveDataDir(*dataFlag, meta.ID, exePath)
	actx := NewContext(meta.ID, dataDir, true)
	actx.localBundle = newLocalBundleUpdate(app, meta, exePath, *webMode)

	// Initialize standalone self-updater (supports sidecar update.json next to executable or in DataDir).
	var updCfg updater.Config
	if opts.Updater != nil {
		updCfg = *opts.Updater
	}
	if updCfg.ToolID == "" {
		updCfg.ToolID = meta.ID
	}
	if updCfg.CurrentVersion == "" {
		updCfg.CurrentVersion = meta.Version
	}
	if updCfg.ConfigPath == "" {
		sidecar := filepath.Join(filepath.Dir(exePath), updater.DefaultConfigFileName)
		if _, err := os.Stat(sidecar); err == nil {
			updCfg.ConfigPath = sidecar
		} else {
			updCfg.ConfigPath = filepath.Join(dataDir, updater.DefaultConfigFileName)
		}
	}
	var server *http.Server
	origBeforeRestart := updCfg.BeforeRestart
	updCfg.BeforeRestart = func() {
		if origBeforeRestart != nil {
			origBeforeRestart()
		}
		if server != nil {
			_ = server.Close()
		}
		if !*webMode {
			mygo.App.Quit()
		}
	}
	actx.Updater = updater.NewManager(updCfg)

	webApp, isWeb := app.(WebApplet)
	handlerApp, isHandler := app.(HandlerProvider)
	nativeApp, isNative := app.(NativeApplet)
	usesWeb := isWeb || isHandler
	if !usesWeb && !isNative {
		return fmt.Errorf("applet %q 必须实现 WebApplet、HandlerProvider 或 NativeApplet 接口", meta.ID)
	}

	if err := app.Init(actx); err != nil {
		return fmt.Errorf("初始化失败: %w", err)
	}
	defer func() { _ = app.Close() }()

	if actx.Updater != nil {
		go func() {
			time.Sleep(2 * time.Second)
			runOnce := func() {
				st := actx.Updater.Status()
				if !st.Config.Configured || !st.Config.AutoCheckOnStart || st.Busy {
					return
				}
				checkCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				_, _ = actx.Updater.Check(checkCtx)
			}
			runOnce()
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				runOnce()
			}
		}()
	}

	var appURL string
	if usesWeb {
		var err error
		server, appURL, err = startAppletWebServer(webApp, handlerApp, *listenAddr, meta, actx)
		if err != nil {
			return err
		}
		defer server.Close()
		actx.BaseURL = appURL

		if *webMode {
			fmt.Printf("[%s v%s] 浏览器调试地址: %s\n", meta.Name, meta.Version, appURL)
			sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			<-sigCtx.Done()
			return nil
		}
	} else if *webMode {
		return errors.New("当前小程序为纯 Native UI 形态，不支持 -web 浏览器模式")
	}

	mygo.App.SetName(meta.ID)
	mygo.App.SetVersion(meta.Version)
	if meta.SingleInstance {
		if !mygo.App.RequestSingleInstanceLock() {
			return nil
		}
	}
	if usesWeb && !mygo.WebViewAvailable() {
		return errors.New("缺少 Microsoft Edge WebView2 Runtime，请安装后重试")
	}

	var win *mygo.Window
	mygo.App.OnSecondInstance(func([]string, string) {
		if win != nil {
			win.Restore()
			win.Show()
			win.Focus()
		}
	})

	mygo.App.WhenReady(func() {
		tbStyle := strings.TrimSpace(opts.TitleBarStyle)
		if tbStyle == "" {
			tbStyle = strings.TrimSpace(meta.TitleBarStyle)
		}
		tbHeight := opts.TitleBarHeight
		if tbHeight <= 0 {
			tbHeight = meta.TitleBarHeight
		}
		wopts := mygo.WindowOptions{
			Title:           fmt.Sprintf("%s v%s", meta.Name, meta.Version),
			Width:           meta.Width,
			Height:          meta.Height,
			MinWidth:        meta.MinWidth,
			MinHeight:       meta.MinHeight,
			BackgroundColor: meta.BackgroundColor,
			TitleBarStyle:   mygo.TitleBarStyle(tbStyle),
			TitleBarHeight:  tbHeight,
			StateKey:        "applet-" + meta.ID,
		}
		if usesWeb {
			wopts.URL = appURL
		} else {
			wopts.Content = ui.View(nativeApp.View)
		}
		win = mygo.NewWindow(wopts)
		if len(opts.IconPNG) > 0 {
			_ = win.SetIcon(opts.IconPNG)
		}
		actx.AttachWindow(win)
		if customizer, ok := app.(WindowCustomizer); ok {
			customizer.ConfigureWindow(win)
		}
		win.OnClosed(mygo.App.Quit)
	})

	return mygo.App.Run()
}

func startAppletWebServer(webApp WebApplet, handlerApp HandlerProvider, listenAddr string, meta Meta, actx *Context) (*http.Server, string, error) {
	ln, err := net.Listen("tcp4", listenAddr)
	if err != nil {
		return nil, "", fmt.Errorf("监听 %s 失败: %w", listenAddr, err)
	}
	if !ln.Addr().(*net.TCPAddr).IP.IsLoopback() {
		ln.Close()
		return nil, "", errors.New("安全限制：仅允许监听本机回环地址 (127.0.0.1)")
	}

	hostAddr := ln.Addr().String()
	origin := "http://" + hostAddr

	fwMux := http.NewServeMux()
	registerFrameworkAPI(fwMux, meta, actx)

	var appHandler http.Handler
	if handlerApp != nil {
		h, err := handlerApp.HTTPHandler(origin)
		if err != nil {
			ln.Close()
			return nil, "", fmt.Errorf("初始化 HTTP 处理器失败: %w", err)
		}
		appHandler = h
	} else {
		mux := http.NewServeMux()
		webApp.RegisterRoutes(mux)
		if assetsFS := webApp.Assets(); assetsFS != nil {
			mux.Handle("/", http.FileServer(http.FS(assetsFS)))
		}
		appHandler = SecureLoopbackMiddleware(hostAddr, mux)
	}

	rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_framework/") {
			SecureLoopbackMiddleware(hostAddr, fwMux).ServeHTTP(w, r)
			return
		}
		appHandler.ServeHTTP(w, r)
	})

	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler:           rootHandler,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			actx.Logf("http server error: %v", err)
		}
	}()
	return srv, origin + "/", nil
}

func registerFrameworkAPI(mux *http.ServeMux, meta Meta, actx *Context) {
	mux.HandleFunc("/_framework/theme.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(frameworkThemeCSS))
	})

	mux.HandleFunc("/_framework/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta":                meta,
			"build":               buildinfo.Current(meta.ID, meta.Name, meta.Version),
			"standalone":          actx.Standalone,
			"data_dir":            actx.DataDir,
			"local_bundle_update": actx.localBundle != nil,
			"host_api_connected":  actx.Host != nil && actx.Host.Connected(),
		})
	})
	registerFrameworkHostBridge(mux, actx)
	if actx.localBundle != nil {
		mux.HandleFunc("/_framework/update/local-bundle", actx.localBundle.serve(actx))
	}

	writeJSON := func(w http.ResponseWriter, status int, payload any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	}

	mux.HandleFunc("/_framework/update/status", func(w http.ResponseWriter, r *http.Request) {
		if actx.Updater == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		writeJSON(w, http.StatusOK, actx.Updater.Status())
	})

	mux.HandleFunc("/_framework/update/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodPut {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if actx.Updater == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "当前模式未启用独立自更新"})
			return
		}
		var req struct {
			Source           string `json:"source"`
			URL              string `json:"url"`
			Token            string `json:"token"`
			ClearToken       bool   `json:"clear_token"`
			AutoCheckOnStart *bool  `json:"auto_check_on_start"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误: " + err.Error()})
			return
		}
		if _, err := actx.Updater.UpdateConfig(req.Source, req.URL, req.Token, req.ClearToken, req.AutoCheckOnStart); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, actx.Updater.Status())
	})

	mux.HandleFunc("/_framework/update/check", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if actx.Updater == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "当前模式未启用独立自更新"})
			return
		}
		if _, err := actx.Updater.Check(r.Context()); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "status": actx.Updater.Status()})
			return
		}
		writeJSON(w, http.StatusOK, actx.Updater.Status())
	})

	mux.HandleFunc("/_framework/update/apply", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		if actx.Updater == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "当前模式未启用独立自更新"})
			return
		}
		if err := actx.Updater.ApplyAndRestart(r.Context()); err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "status": actx.Updater.Status()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": true, "status": actx.Updater.Status()})
	})
}

// SecureLoopbackMiddleware enforces X-Content-Type-Options, expected Host, and same-origin
// checks for state-mutating requests on loopback HTTP servers.
func SecureLoopbackMiddleware(expectedHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if expectedHost != "" && r.Host != expectedHost {
			http.Error(w, "invalid host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "invalid origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
