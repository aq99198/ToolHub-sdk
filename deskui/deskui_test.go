package deskui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBuildPaletteAllPresetsLightAndDark(t *testing.T) {
	for _, preset := range []string{PresetBlue, PresetTeal, PresetEmerald, PresetAmber, "unknown"} {
		light := BuildPalette(false, preset)
		dark := BuildPalette(true, preset)
		if light.Dark || !dark.Dark {
			t.Fatalf("dark flag mismatch for preset %q", preset)
		}
		if light.Brand == dark.Brand && preset != "unknown" {
			// Ensure palettes carry distinct light/dark foreground accents
			t.Fatalf("expected distinct light/dark canvas for %q", preset)
		}
		if light.Canvas == dark.Canvas {
			t.Fatalf("expected distinct light/dark canvas for %q", preset)
		}
	}
}

func TestInitialThemeAndPresetFromEnv(t *testing.T) {
	t.Setenv("AGENTHUB_THEME", "")
	t.Setenv("AGENTHUB_ACCENT", "")
	if !InitialDark(true) || InitialDark(false) {
		t.Fatalf("expected InitialDark to fall back to systemDark when env is unset")
	}
	if got := InitialPreset(); got != PresetBlue {
		t.Fatalf("expected default preset %q, got %q", PresetBlue, got)
	}
	t.Setenv("AGENTHUB_THEME", "light")
	t.Setenv("AGENTHUB_ACCENT", "teal")
	if InitialDark(true) {
		t.Fatalf("expected light theme override from env")
	}
	if got := InitialPreset(); got != PresetTeal {
		t.Fatalf("expected teal preset override from env, got %q", got)
	}
	t.Setenv("AGENTHUB_THEME", "dark")
	t.Setenv("AGENTHUB_ACCENT", "invalid-preset")
	if !InitialDark(false) {
		t.Fatalf("expected dark theme override from env")
	}
	if got := InitialPreset(); got != PresetBlue {
		t.Fatalf("expected invalid accent to fall back to %q, got %q", PresetBlue, got)
	}
}

func TestShellAndComponentsRenderHeadlessly(t *testing.T) {
	nav := "home"
	dark := false
	preset := PresetBlue
	view := func(c *ui.Context) {
		p := ApplyTheme(c, dark, preset)
		Shell(c, p, ShellConfig{
			Title:      "示例工具",
			Subtitle:   "纯原生桌面框架",
			Version:    "1.0.0",
			LogoIcon:   IconTable,
			StatusText: "本地就绪",
			StatusTone: ToneSuccess,
			NavItems: []NavItem{
				{ID: "home", Label: "工作台", Icon: IconHome, Badge: "3", Section: "核心功能"},
				{ID: "settings", Label: "偏好设置", Icon: IconSettings, Section: "系统"},
			},
			Selected:      &nav,
			OnToggleTheme: func() { dark = !dark },
			SidebarFooter: func() {
				InfoCard(c, p, ToneSuccess, IconShield, "本地离线", "零浏览器依赖")
			},
		}, func() {
			if nav == "home" {
				PageTitle(c, p, "工作台", "开箱即用的高颜值桌面框架", nil)
				Banner(c, p, ToneBrand, "SDK", "直接引用 ToolHub-sdk/deskui")
				Card(c, p, 12, 14, func() {
					FileTile(c, p, "输入文件", "demo.csv", "已就绪", true, nil)
				})
				ui.Row(c).Gap(10).Children(func() {
					KPICard(c, p, "记录数", "42", "示例", ToneBrand, IconCheckCircle)
					KPICard(c, p, "变更", "~3", "示例", ToneWarning, IconDiff)
				})
				Card(c, p, 12, 14, func() {
					EmptyState(c, p, IconInbox, "暂无数据", "点击添加示例", "加载", func() {})
				}).Grow(1)
				InspectorStrip(c, p, "正常", ToneSuccess, "详情", "内容预览")
			} else {
				PageTitle(c, p, "偏好设置", "切换外观与配色", nil)
				Card(c, p, 10, 16, func() {
					SettingRow(c, p, "深色模式", "自动适配", func() {
						DotBadge(c, p, "已开启", ToneBrand)
					})
				})
				ui.Spacer(c).Grow(1)
			}
			StatusBar(c, p, "一切就绪", false, false, "v1.0.0")
		})
	}

	tester := ui.NewTester(view, 1024, 680)
	tester.Frame()
	dark = true
	preset = PresetEmerald
	nav = "settings"
	tester.Frame()
}
