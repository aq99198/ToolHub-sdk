package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/aq99198/ToolHub-sdk/manifest"
)

const sdkModulePath = "github.com/aq99198/ToolHub-sdk"

type tmplData struct {
	SDKModule string
	SDKVer    string
	Module    string
	ID        string
	Name      string
	Version   string
	Category  string
	Summary   string
	Author    string
	Type      string
}

func scaffoldProject(dir string, m *manifest.Manifest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := manifest.Save(dir, m); err != nil {
		return err
	}

	data := tmplData{
		SDKModule: sdkModulePath,
		SDKVer:    defaultSDKVersion(),
		Module:    m.ID,
		ID:        m.ID,
		Name:      m.Name,
		Version:   m.Version,
		Category:  m.Category,
		Summary:   m.Summary,
		Author:    m.Author,
		Type:      m.Type,
	}

	files := map[string]string{
		".gitignore": tmplGitignore,
		"AGENTS.md":  tmplAgentsMD,
	}

	switch m.Type {
	case "deskapp":
		files["app.json"] = tmplDeskAppJSON
		files["main.js"] = tmplDeskAppJS
	case "go-web":
		files["go.mod"] = tmplGoMod
		files["main.go"] = tmplGoWebMain
		files["web/index.html"] = tmplGoWebHTML
	case "go-native":
		files["go.mod"] = tmplGoMod
		files["main.go"] = tmplGoNativeMain
	case "web":
		files["index.html"] = tmplPureWebHTML
		files["app.js"] = tmplPureWebJS
		files["style.css"] = tmplPureWebCSS
	default:
		return fmt.Errorf("不支持的模板类型: %s", m.Type)
	}

	for rel, rawTmpl := range files {
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		var out strings.Builder
		funcs := template.FuncMap{
			"jsq": func(s string) string {
				b, _ := json.Marshal(s)
				return string(b)
			},
		}
		t, err := template.New(rel).Delims("[[", "]]").Funcs(funcs).Parse(rawTmpl)
		if err != nil {
			return fmt.Errorf("解析模板 %s 失败: %w", rel, err)
		}
		if err := t.Execute(&out, data); err != nil {
			return fmt.Errorf("渲染模板 %s 失败: %w", rel, err)
		}
		if err := os.WriteFile(dst, []byte(out.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

const tmplGitignore = `/dist/
*.exe
*.syso
*.log
.DS_Store
Thumbs.db
`

const tmplGoMod = `module [[.Module]]

go 1.27.3

require [[.SDKModule]] [[.SDKVer]]
`

const tmplGoWebMain = `package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"time"

	"[[.SDKModule]]/applet"
)

//go:embed web
var webFS embed.FS

type myApplet struct {
	ctx *applet.Context
}

func (a *myApplet) Meta() applet.Meta {
	return applet.Meta{
		ID:             "[[.ID]]",
		Name:           "[[.Name]]",
		Version:        "[[.Version]]",
		Category:       "[[.Category]]",
		Summary:        "[[.Summary]]",
		Author:         "[[.Author]]",
		Mode:           "web",
		Width:          1040,
		Height:         720,
		MinWidth:       760,
		MinHeight:      560,
		SingleInstance: true,
	}
}

func (a *myApplet) Init(ctx *applet.Context) error {
	a.ctx = ctx
	return nil
}

func (a *myApplet) Close() error {
	return nil
}

func (a *myApplet) Assets() fs.FS {
	sub, _ := fs.Sub(webFS, "web")
	return sub
}

func (a *myApplet) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":       true,
			"app":      a.Meta().ID,
			"version":  a.Meta().Version,
			"data_dir": a.ctx.DataDir,
			"time":     time.Now().Format(time.RFC3339),
		})
	})
}

func main() {
	if err := applet.RunStandalone(&myApplet{}, applet.StandaloneOptions{}); err != nil {
		log.Fatal(err)
	}
}
`

const tmplGoWebHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>[[.Name]]</title>
  <link rel="stylesheet" href="/_framework/theme.css" />
  <style>
    body { padding: 24px; }
    .card {
      max-width: 720px;
      margin: 0 auto;
      background: var(--th-surface);
      border: 1px solid var(--th-border);
      border-radius: var(--th-radius);
      padding: 20px 24px;
    }
    h1 { margin: 0 0 6px; font-size: 20px; }
    .muted { color: var(--th-muted); font-size: 13px; margin-bottom: 16px; }
    button {
      background: var(--th-accent);
      color: #fff;
      border: none;
      border-radius: 8px;
      padding: 8px 16px;
      cursor: pointer;
      font-size: 13.5px;
    }
    button:hover { background: var(--th-accent-hover); }
    pre {
      margin-top: 14px;
      background: #0f172a;
      color: #e2e8f0;
      padding: 12px 14px;
      border-radius: 8px;
      overflow: auto;
      font-size: 12.5px;
    }
  </style>
</head>
<body>
  <div class="card">
    <h1>[[.Name]]</h1>
    <div class="muted">基于 ToolHub SDK（Go + MyGo WebView2）构建 · 工具 ID: <code>[[.ID]]</code></div>
    <button id="btnPing">测试 Go 后端接口 (/api/ping)</button>
    <pre id="out">点击上方按钮调用本地 Go 接口…</pre>
  </div>
  <script>
    document.getElementById('btnPing').onclick = async () => {
      const res = await fetch('/api/ping');
      const data = await res.json();
      document.getElementById('out').textContent = JSON.stringify(data, null, 2);
    };
  </script>
</body>
</html>
`

const tmplGoNativeMain = `package main

import (
	"fmt"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"[[.SDKModule]]/applet"
	"[[.SDKModule]]/deskui"
)

type myNativeApplet struct {
	ctx             *applet.Context
	win             *mygo.Window
	activeNav       string
	count           int
	darkOverride    int // 0=跟随宿主/系统 1=浅色 2=深色
	lastAppliedDark int
	presetIdx       int // -1=跟随宿主默认 0=极简蓝 1=深空青 2=沉稳翠 3=活力橙
}

func (a *myNativeApplet) Meta() applet.Meta {
	return applet.Meta{
		ID:             "[[.ID]]",
		Name:           "[[.Name]]",
		Version:        "[[.Version]]",
		Category:       "[[.Category]]",
		Summary:        "[[.Summary]]",
		Author:         "[[.Author]]",
		Mode:           "native",
		Width:          1040,
		Height:         680,
		MinWidth:       820,
		MinHeight:      540,
		TitleBarStyle:  string(mygo.TitleBarHiddenInset),
		TitleBarHeight: 52,
		SingleInstance: true,
	}
}

func (a *myNativeApplet) ConfigureWindow(w *mygo.Window) {
	a.win = w
	a.syncWindowChrome(deskui.InitialDark(mygo.Theme.IsDark()))
}

func (a *myNativeApplet) syncWindowChrome(dark bool) {
	if a.win == nil {
		return
	}
	st := 1
	src := mygo.ThemeLight
	bg := "#ffffff"
	if dark {
		st = 2
		src = mygo.ThemeDark
		bg = "#0f131a"
	}
	if a.lastAppliedDark == st {
		return
	}
	a.lastAppliedDark = st
	a.win.SetWindowButtonsTheme(src)
	_ = a.win.SetBackgroundColor(bg)
}

func (a *myNativeApplet) Init(ctx *applet.Context) error {
	a.ctx = ctx
	a.activeNav = "home"
	switch deskui.InitialPreset() {
	case deskui.PresetTeal:
		a.presetIdx = 1
	case deskui.PresetEmerald:
		a.presetIdx = 2
	case deskui.PresetAmber:
		a.presetIdx = 3
	default:
		a.presetIdx = 0
	}
	return nil
}

func (a *myNativeApplet) Close() error {
	return nil
}

func (a *myNativeApplet) activePreset() string {
	switch a.presetIdx {
	case 1:
		return deskui.PresetTeal
	case 2:
		return deskui.PresetEmerald
	case 3:
		return deskui.PresetAmber
	default:
		return deskui.PresetBlue
	}
}

func (a *myNativeApplet) View(c *ui.Context) {
	if a.activeNav == "" {
		a.activeNav = "home"
	}
	dark := deskui.InitialDark(c.Theme().Dark)
	if a.darkOverride == 1 {
		dark = false
	} else if a.darkOverride == 2 {
		dark = true
	}
	a.syncWindowChrome(dark)
	p := deskui.ApplyTheme(c, dark, a.activePreset())

	deskui.Shell(c, p, deskui.ShellConfig{
		Title:      "[[.Name]]",
		Subtitle:   "[[.Summary]]",
		Version:    "[[.Version]]",
		LogoIcon:   deskui.IconSparkles,
		StatusText: "本地就绪",
		StatusTone: deskui.ToneSuccess,
		NavItems: []deskui.NavItem{
			{ID: "home", Label: "工作台", Icon: deskui.IconHome, Badge: fmt.Sprintf("%d", a.count), Section: "核心工作区"},
			{ID: "settings", Label: "偏好设置", Icon: deskui.IconSettings, Section: "系统与外观"},
		},
		Selected: &a.activeNav,
		OnToggleTheme: func() {
			if dark {
				a.darkOverride = 1
			} else {
				a.darkOverride = 2
			}
		},
		SidebarFooter: func() {
			deskui.InfoCard(c, p, deskui.ToneSuccess, deskui.IconShield, "本地离线运行", "纯原生 Go+MyGo 界面，零浏览器依赖、零黑框弹窗。")
		},
	}, func() {
		if a.activeNav == "settings" {
			deskui.PageTitle(c, p, "偏好与外观", "内置浅色丝绸 / 深色曜石与四套品牌配色", nil)
			deskui.Card(c, p, 8, 18, func() {
				ui.Column(c).Children(func() {
					deskui.SettingRow(c, p, "外观模式", "默认跟随系统，也可手动锁定浅色或深色", func() {
						ui.Segmented(c, &a.darkOverride, "跟随系统", "浅色", "深色")
					})
					ui.Divider(c)
					deskui.SettingRow(c, p, "品牌主题配色", "实时切换全局主色调与卡片强调色", func() {
						ui.Segmented(c, &a.presetIdx, "极简蓝", "深空青", "沉稳翠", "活力橙")
					})
				})
			})
			ui.Spacer(c).Grow(1)
		} else {
			deskui.PageTitle(c, p, "[[.Name]]", "[[.Summary]]", func() {
				if ui.PrimaryButton(c, "点击 +1").Clicked() {
					a.count++
				}
			})
			ui.Row(c).Gap(10).Children(func() {
				deskui.KPICard(c, p, "示例计数", fmt.Sprintf("%d", a.count), "点击右上角按钮更新", deskui.ToneBrand, deskui.IconCheckCircle)
				deskui.KPICard(c, p, "运行形态", "原生 GPU", "零浏览器 / 零黑框", deskui.ToneSuccess, deskui.IconShield)
			})
			deskui.Card(c, p, 14, 16, func() {
				deskui.EmptyState(c, p, deskui.IconInbox, "在这里开始构建业务功能", "所有 UI 外壳、主题配色与图标均已由 ToolHub-sdk/deskui 天然提供", "重置计数", func() {
					a.count = 0
				})
			}).Grow(1)
		}
		deskui.StatusBar(c, p, "已就绪 · 直接基于 ToolHub-sdk/deskui 扩展业务页面即可", false, false, "v[[.Version]]")
	})
}

func main() {
	if err := applet.RunStandalone(&myNativeApplet{}, applet.StandaloneOptions{Version: "[[.Version]]"}); err != nil {
		log.Fatal(err)
	}
}
`

const tmplPureWebHTML = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>[[.Name]]</title>
  <link rel="stylesheet" href="./style.css" />
</head>
<body>
  <main class="panel">
    <h1>[[.Name]]</h1>
    <p class="desc">[[.Summary]]</p>
    <div class="meta">
      ToolHub 本地 Web 工具（自动运行在 <code>127.0.0.1</code> 安全上下文，原生支持 WebSerial / WebBluetooth）
    </div>
    <div class="actions">
      <button id="btnCheckCaps">检测浏览器硬件能力</button>
    </div>
    <pre id="output">准备就绪…</pre>
  </main>
  <script type="module" src="./app.js"></script>
</body>
</html>
`

const tmplPureWebJS = `const out = document.getElementById('output');
document.getElementById('btnCheckCaps').addEventListener('click', () => {
  const info = {
    origin: window.location.origin,
    secureContext: window.isSecureContext,
    webSerial: 'serial' in navigator,
    webBluetooth: 'bluetooth' in navigator,
    webUSB: 'usb' in navigator,
    time: new Date().toLocaleString()
  };
  out.textContent = JSON.stringify(info, null, 2);
});
`

const tmplPureWebCSS = `* { box-sizing: border-box; }
body {
  margin: 0;
  padding: 28px;
  background: #f8fafc;
  color: #0f172a;
  font-family: "Segoe UI", "Microsoft YaHei UI", system-ui, sans-serif;
}
.panel {
  max-width: 720px;
  margin: 0 auto;
  background: #ffffff;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
  padding: 24px;
}
h1 { margin: 0 0 6px; font-size: 20px; }
.desc { margin: 0 0 12px; color: #475569; font-size: 13.5px; }
.meta {
  background: #eff6ff;
  color: #1e40af;
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 12.5px;
  margin-bottom: 16px;
}
button {
  background: #2563eb;
  color: #fff;
  border: none;
  border-radius: 8px;
  padding: 8px 16px;
  cursor: pointer;
  font-size: 13.5px;
}
button:hover { background: #1d4ed8; }
pre {
  margin-top: 14px;
  background: #0f172a;
  color: #e2e8f0;
  padding: 12px 14px;
  border-radius: 8px;
  overflow: auto;
  font-size: 12.5px;
}
`

const tmplDeskAppJSON = `{
  "title": [[jsq .Name]],
  "subtitle": [[jsq .Summary]],
  "version": [[jsq .Version]],
  "preset": "blue",
  "width": 1000,
  "height": 660,
  "min_width": 760,
  "min_height": 500,
  "status_text": "极轻原生就绪",
  "status_tone": "success",
  "footer_title": "宿主共享原生 GPU",
  "footer_desc": "零 Go 编译器依赖、包体积仅数 KB，渲染效果与原生 exe 完全一致。",
  "nav": [
    { "id": "home", "label": "工作台", "icon": "home", "section": "核心工作区" },
    { "id": "settings", "label": "偏好设置", "icon": "settings", "section": "系统与外观" }
  ]
}
`

const tmplDeskAppJS = `function init(host) {
  return {
    count: 0,
    note: "",
    status: "已就绪 · 宿主共享 MyGo + deskui 原生 GPU 引擎（包体积仅数 KB）",
    statusErr: false
  };
}

function onAction(action, payload, state, host) {
  if (action === "inc") {
    state.count = (state.count || 0) + 1;
    state.status = "计数已更新为 " + state.count;
    state.statusErr = false;
  } else if (action === "reset") {
    state.count = 0;
    state.note = "";
    state.status = "已重置状态";
    state.statusErr = false;
  } else if (action === "copy") {
    host.clipboardWrite("计数=" + state.count + " " + (state.note || ""));
    state.status = "已复制结果到剪贴板";
    state.statusErr = false;
  }
  return state;
}

function render(state) {
  return {
    status: state.status || "",
    status_err: !!state.statusErr,
    nav_badges: { home: String(state.count || 0) },
    pages: {
      home: [
        { type: "page_title", title: [[jsq .Name]], desc: [[jsq .Summary]], actions: [
          { type: "button", label: "复制结果", action: "copy" },
          { type: "primary_button", label: "计数 +1", action: "inc" }
        ]},
        { type: "row", gap: 10, children: [
          { type: "kpi", label: "当前计数", value: String(state.count || 0), hint: "点击右上角更新", tone: "brand", icon: "check" },
          { type: "kpi", label: "运行模式", value: "极轻原生", hint: "共享宿主 GPU 引擎", tone: "success", icon: "shield" }
        ]},
        { type: "card", grow: 1, children: [
          { type: "text_input", bind: "note", placeholder: "输入备注文本，点击复制结果…" },
          { type: "empty", icon: "inbox", title: "在这里构建你的业务界面", desc: "只需编辑 app.json + main.js，打包体积仅数 KB，跨 Win/macOS/Linux 免编译分发", action_label: "重置示例", action: "reset" }
        ]}
      ],
      settings: [
        { type: "page_title", title: "偏好设置", desc: "自动跟随 AgentHub 主题与极简蓝主色" },
        { type: "banner", tone: "brand", badge: "DeskApp Runtime", text: "由 AgentHub 内置 Go+MyGo + deskui 原生引擎驱动，零浏览器、零黑框弹窗。" },
        { type: "card", children: [{ type: "theme_controls" }] },
        { type: "spacer", grow: 1 }
      ]
    }
  };
}
`

const tmplAgentsMD = `# ToolHub 工具开发指南（AI 协作规范）

本项目基于 **ToolHub SDK**（` + "`" + `[[.SDKModule]]` + "`" + `）与 ` + "`thdev`" + ` 脚手架开发。

开发、调试或打包前请阅读[本项目的 ToolHub 开发 Skill](.agents/skills/toolhub-applet-dev/SKILL.md)。

## 核心规范

1. **版本与清单**：发版前务必同步更新 ` + "`toolhub.json`" + ` 中的 ` + "`version`" + ` 与 ` + "`changelog`" + `（Go 项目同时保持 ` + "`Meta().Version`" + ` 一致或由 ` + "`thdev build`" + ` 通过 ldflags 自动注入）。
2. **数据目录隔离**（Go 项目）：所有本地配置、缓存、录制日志统一写入 ` + "`ctx.DataDir`" + `，禁止写死绝对路径。
3. **禁止手写窗口启动样板**（Go 项目）：统一通过 ` + "`applet.RunStandalone`" + ` 托管，不要手动调用 ` + "`mygo.App.Run()`" + ` 或绑定非回环地址。
4. **常用命令**：
   - 本地调试：` + "`thdev dev`" + `（Go Web 工具默认打开浏览器调试，加 ` + "`--desktop`" + ` 启动桌面窗口）
   - 校验检查：` + "`thdev check`" + `
   - 编译打包：` + "`thdev build`" + `
   - 发布上线：` + "`thdev publish`" + `（免登录，自动读取 PC 端「开发者模式」写入的本机授权码）
`
