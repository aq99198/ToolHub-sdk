// Package deskui provides ToolHub/AgentHub's built-in pure-native Go+MyGo desktop UI framework.
// It reproduces the Crisp Silk (light) and Deep Obsidian Aurora (dark) shell aesthetics—52px topbar,
// 212px grouped sidebar, elevated hairline cards, tabular KPI cards, file-picker tiles, status pills,
// empty states, setting rows, and 18 crisp Lucide-compatible stroke icons—directly from the SDK so
// generated tools never need to copy boilerplate UI files.
package deskui

import (
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Tone identifies a semantic color role across badges, pills, KPI cards, banners, and inspector strips.
type Tone string

const (
	ToneBrand   Tone = "brand"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneDanger  Tone = "danger"
	TonePurple  Tone = "purple"
	ToneNeutral Tone = "neutral"
)

// Built-in brand accent presets.
const (
	PresetBlue    = "blue"    // 商务极简蓝（默认）
	PresetTeal    = "teal"    // 科技深空青
	PresetEmerald = "emerald" // 财务沉稳翠
	PresetAmber   = "amber"   // 活力暖橙
)

// InitialDark resolves the default dark-mode setting for a deskui tool.
// When launched from AgentHub/ToolHub, AGENTHUB_THEME ("light" | "dark") takes priority
// so child tools match the host window seamlessly; otherwise it falls back to systemDark.
func InitialDark(systemDark bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGENTHUB_THEME"))) {
	case "light":
		return false
	case "dark":
		return true
	default:
		return systemDark
	}
}

// InitialPreset resolves the default brand accent preset for a deskui tool.
// Honors AGENTHUB_ACCENT when valid and defaults to PresetBlue to match AgentHub.
func InitialPreset() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGENTHUB_ACCENT"))) {
	case PresetBlue, PresetTeal, PresetEmerald, PresetAmber:
		return strings.ToLower(strings.TrimSpace(os.Getenv("AGENTHUB_ACCENT")))
	default:
		return PresetBlue
	}
}

// Palette holds cohesive light/dark surface, border, ink, shadow, and semantic accent tokens.
type Palette struct {
	Dark         bool
	Preset       string
	Canvas       ui.Color
	Sidebar      ui.Color
	Topbar       ui.Color
	Card         ui.Color
	Subtle       ui.Color
	Input        ui.Color
	Hover        ui.Color
	Pill         ui.Color
	Divider      ui.Color
	Border       ui.Color
	BorderStrong ui.Color
	Ink          ui.Color
	InkSecondary ui.Color
	Muted        ui.Color
	Brand        ui.Color
	BrandStart   ui.Color
	BrandEnd     ui.Color
	BrandHover   ui.Color
	BrandPressed ui.Color
	BrandSoft    ui.Color
	BrandBorder  ui.Color
	Success      ui.Color
	SuccessSoft  ui.Color
	Warning      ui.Color
	WarningSoft  ui.Color
	Danger       ui.Color
	DangerSoft   ui.Color
	Purple       ui.Color
	PurpleSoft   ui.Color
	Neutral      ui.Color
	NeutralSoft  ui.Color
	ShadowCard   ui.Color
	ShadowBrand  ui.Color
}

// BuildPalette resolves a harmonious light or dark palette for the given brand preset.
func BuildPalette(dark bool, preset string) Palette {
	pKey := strings.ToLower(strings.TrimSpace(preset))
	var bStartL, bEndL, bSolidL, bHovL, bPrsL, bSoftL, bBdrL string
	var bStartD, bEndD, bSolidD, bHovD, bPrsD, bSoftD, bBdrD string
	switch pKey {
	case PresetTeal:
		bStartL, bEndL, bSolidL, bHovL, bPrsL, bSoftL, bBdrL = "#0d9488", "#0ea5e9", "#0d9488", "#0f766e", "#115e59", "#e6f7f5", "#99f6e4"
		bStartD, bEndD, bSolidD, bHovD, bPrsD, bSoftD, bBdrD = "#14b8a6", "#06b6d4", "#2dd4bf", "#5eead4", "#0d9488", "#122f30", "#115e59"
	case PresetEmerald:
		bStartL, bEndL, bSolidL, bHovL, bPrsL, bSoftL, bBdrL = "#059669", "#0d9488", "#059669", "#047857", "#065f46", "#e7f7f1", "#a7f3d0"
		bStartD, bEndD, bSolidD, bHovD, bPrsD, bSoftD, bBdrD = "#10b981", "#14b8a6", "#34d399", "#6ee7b7", "#059669", "#0d2b22", "#065f46"
	case PresetAmber:
		bStartL, bEndL, bSolidL, bHovL, bPrsL, bSoftL, bBdrL = "#d97706", "#f97316", "#d97706", "#b45309", "#92400e", "#fdf3e3", "#fde68a"
		bStartD, bEndD, bSolidD, bHovD, bPrsD, bSoftD, bBdrD = "#f59e0b", "#fb923c", "#fbbf24", "#fcd34d", "#d97706", "#30210e", "#78350f"
	default:
		pKey = PresetBlue
		bStartL, bEndL, bSolidL, bHovL, bPrsL, bSoftL, bBdrL = "#2563eb", "#0ea5e9", "#2563eb", "#1d4ed8", "#1e40af", "#e9f0fd", "#bfdbfe"
		bStartD, bEndD, bSolidD, bHovD, bPrsD, bSoftD, bBdrD = "#3b82f6", "#06b6d4", "#60a5fa", "#93c5fd", "#2563eb", "#192a46", "#1e40af"
	}

	if !dark {
		return Palette{
			Dark:         false,
			Preset:       pKey,
			Canvas:       ui.Hex("#ffffff"),
			Sidebar:      ui.Hex("#f5f6f9"),
			Topbar:       ui.Hex("#ffffff"),
			Card:         ui.Hex("#ffffff"),
			Subtle:       ui.Hex("#f7f8fb"),
			Input:        ui.Hex("#f1f3f8"),
			Hover:        ui.Hex("#eef1f6"),
			Pill:         ui.Hex("#eef1f6"),
			Divider:      ui.RGBA(15, 23, 42, 0.08),
			Border:       ui.RGBA(15, 23, 42, 0.09),
			BorderStrong: ui.RGBA(15, 23, 42, 0.16),
			Ink:          ui.Hex("#182234"),
			InkSecondary: ui.Hex("#4c5a70"),
			Muted:        ui.Hex("#5f6b7d"),
			Brand:        ui.Hex(bSolidL),
			BrandStart:   ui.Hex(bStartL),
			BrandEnd:     ui.Hex(bEndL),
			BrandHover:   ui.Hex(bHovL),
			BrandPressed: ui.Hex(bPrsL),
			BrandSoft:    ui.Hex(bSoftL),
			BrandBorder:  ui.Hex(bBdrL),
			Success:      ui.Hex("#047857"),
			SuccessSoft:  ui.RGBA(16, 185, 129, 0.12),
			Warning:      ui.Hex("#b45309"),
			WarningSoft:  ui.RGBA(245, 158, 11, 0.14),
			Danger:       ui.Hex("#dc2626"),
			DangerSoft:   ui.RGBA(239, 68, 68, 0.12),
			Purple:       ui.Hex("#7c3aed"),
			PurpleSoft:   ui.RGBA(124, 58, 237, 0.11),
			Neutral:      ui.Hex("#4c5a70"),
			NeutralSoft:  ui.Hex("#eef1f6"),
			ShadowCard:   ui.RGBA(15, 23, 42, 0.045),
			ShadowBrand:  ui.RGBA(37, 99, 235, 0.22),
		}
	}
	return Palette{
		Dark:         true,
		Preset:       pKey,
		Canvas:       ui.Hex("#0f131a"),
		Sidebar:      ui.Hex("#141923"),
		Topbar:       ui.Hex("#0f131a"),
		Card:         ui.Hex("#171d28"),
		Subtle:       ui.Hex("#131822"),
		Input:        ui.Hex("#1b2230"),
		Hover:        ui.Hex("#1f2736"),
		Pill:         ui.Hex("#202838"),
		Divider:      ui.RGBA(255, 255, 255, 0.10),
		Border:       ui.RGBA(255, 255, 255, 0.11),
		BorderStrong: ui.RGBA(255, 255, 255, 0.20),
		Ink:          ui.Hex("#eef2f9"),
		InkSecondary: ui.Hex("#b6c4da"),
		Muted:        ui.Hex("#8fa0b8"),
		Brand:        ui.Hex(bSolidD),
		BrandStart:   ui.Hex(bStartD),
		BrandEnd:     ui.Hex(bEndD),
		BrandHover:   ui.Hex(bHovD),
		BrandPressed: ui.Hex(bPrsD),
		BrandSoft:    ui.Hex(bSoftD),
		BrandBorder:  ui.Hex(bBdrD),
		Success:      ui.Hex("#34d399"),
		SuccessSoft:  ui.RGBA(52, 211, 153, 0.16),
		Warning:      ui.Hex("#fbbf24"),
		WarningSoft:  ui.RGBA(251, 191, 36, 0.18),
		Danger:       ui.Hex("#f87171"),
		DangerSoft:   ui.RGBA(248, 113, 113, 0.18),
		Purple:       ui.Hex("#a78bfa"),
		PurpleSoft:   ui.RGBA(167, 139, 250, 0.18),
		Neutral:      ui.Hex("#b6c4da"),
		NeutralSoft:  ui.Hex("#202838"),
		ShadowCard:   ui.RGBA(0, 0, 0, 0.30),
		ShadowBrand:  ui.RGBA(6, 182, 212, 0.20),
	}
}

// ApplyTheme applies the cohesive widget theme so built-in mygo/ui controls match the shell palette.
func ApplyTheme(c *ui.Context, dark bool, preset string) Palette {
	p := BuildPalette(dark, preset)
	accentBg := p.Brand
	accentText := ui.Hex("#ffffff")
	if dark && p.Preset == PresetBlue {
		accentBg = ui.Hex("#2563eb")
	} else if dark && (p.Preset == PresetAmber || p.Preset == PresetTeal || p.Preset == PresetEmerald) {
		accentText = ui.Hex("#0f131a")
	}
	c.SetTheme(&ui.Theme{
		Dark:            dark,
		Background:      p.Canvas,
		Surface:         p.Card,
		SurfaceHover:    p.Hover,
		SurfacePressed:  p.Pill,
		Border:          p.BorderStrong,
		Text:            p.Ink,
		TextMuted:       p.Muted,
		Accent:          accentBg,
		AccentHover:     p.BrandHover,
		AccentPressed:   p.BrandPressed,
		AccentText:      accentText,
		InactiveAccent:  accentBg,
		Danger:          p.Danger,
		Warning:         p.Warning,
		Success:         p.Success,
		Selection:       p.BrandSoft,
		Focus:           p.Brand,
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       p.BorderStrong,
		Radius:          9,
		Spacing:         4,
		FontSize:        13,
	})
	return p
}

// ToneColors resolves the foreground and soft background pair for a semantic tone.
func (p Palette) ToneColors(tone Tone) (fg, bg ui.Color) {
	switch tone {
	case ToneBrand:
		return p.Brand, p.BrandSoft
	case ToneSuccess:
		return p.Success, p.SuccessSoft
	case ToneWarning:
		return p.Warning, p.WarningSoft
	case ToneDanger:
		return p.Danger, p.DangerSoft
	case TonePurple:
		return p.Purple, p.PurpleSoft
	default:
		return p.Neutral, p.NeutralSoft
	}
}

// Built-in minimal Lucide-compatible stroke SVG icons (24x24, stroke=currentColor).
var (
	IconTable       = mustStrokeSVG("<rect x='3' y='3' width='18' height='18' rx='2'/><path d='M3 9h18M3 15h18M9 3v18'/>")
	IconFile        = mustStrokeSVG("<path d='M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z'/><polyline points='14 2 14 8 20 8'/><line x1='8' y1='13' x2='16' y2='13'/><line x1='8' y1='17' x2='13' y2='17'/>")
	IconPlusCircle  = mustStrokeSVG("<circle cx='12' cy='12' r='9'/><path d='M12 8v8M8 12h8'/>")
	IconMinusCircle = mustStrokeSVG("<circle cx='12' cy='12' r='9'/><path d='M8 12h8'/>")
	IconDiff        = mustStrokeSVG("<path d='M12 3v14M5 10h14M5 21h14'/>")
	IconCheckCircle = mustStrokeSVG("<circle cx='12' cy='12' r='9'/><path d='m9 12 2 2 4-4'/>")
	IconArrowRight  = mustStrokeSVG("<path d='M5 12h14M13 6l6 6-6 6'/>")
	IconInbox       = mustStrokeSVG("<polyline points='22 12 16 12 14 15 10 15 8 12 2 12'/><path d='M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z'/>")
	IconDownload    = mustStrokeSVG("<path d='M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4'/><polyline points='7 10 12 15 17 10'/><line x1='12' y1='15' x2='12' y2='3'/>")
	IconRefresh     = mustStrokeSVG("<path d='M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8'/><path d='M3 3v5h5'/><path d='M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16'/><path d='M16 16h5v5'/>")
	IconSun         = mustStrokeSVG("<circle cx='12' cy='12' r='4'/><path d='M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41'/>")
	IconMoon        = mustStrokeSVG("<path d='M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z'/>")
	IconSparkles    = mustStrokeSVG("<path d='m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z'/>")
	IconHome        = mustStrokeSVG("<path d='m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z'/><polyline points='9 22 9 12 15 12 15 22'/>")
	IconHistory     = mustStrokeSVG("<path d='M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8'/><path d='M3 3v5h5'/><path d='M12 7v5l4 2'/>")
	IconSettings    = mustStrokeSVG("<circle cx='12' cy='12' r='3'/><path d='M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z'/>")
	IconShield      = mustStrokeSVG("<path d='M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z'/><path d='m9 12 2 2 4-4'/>")
	IconLayers      = mustStrokeSVG("<polygon points='12 2 2 7 12 12 22 7 12 2'/><polyline points='2 17 12 22 22 17'/><polyline points='2 12 12 17 22 12'/>")
)

func mustStrokeSVG(inner string) *ui.SVG {
	src := "<svg xmlns='http://www.w3.org/2000/svg' width='24' height='24' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='2' stroke-linecap='round' stroke-linejoin='round'>" + inner + "</svg>"
	return ui.MustParseSVG([]byte(src))
}

// NavItem configures a single navigation item inside Shell's left sidebar.
type NavItem struct {
	ID      string
	Label   string
	Icon    *ui.SVG
	Badge   string
	Section string // Optional section heading rendered before this item when changed
}

// ShellConfig configures the 52px Topbar + 212px Sidebar multi-page desktop frame.
type ShellConfig struct {
	Title         string
	Subtitle      string
	Version       string
	BadgeText     string
	LogoIcon      *ui.SVG
	StatusText    string
	StatusTone    Tone
	StatusBusy    bool
	NavItems      []NavItem
	Selected      *string
	SidebarWidth  float32
	OnToggleTheme func()
	TopActions    func()
	SidebarFooter func()
}

// Shell renders the complete desktop application shell: crisp 52px topbar over a grouped sidebar and main workspace.
func Shell(c *ui.Context, p Palette, cfg ShellConfig, content func()) ui.Element {
	sbWidth := cfg.SidebarWidth
	if sbWidth <= 0 {
		sbWidth = 212
	}
	bar := c.TitleBar()
	topH := float32(52)
	if bar.Height > topH {
		topH = bar.Height
	}
	padL := float32(16)
	if bar.Left > 0 {
		padL = bar.Left + 12
	}
	padR := float32(16)
	if bar.Right > 0 {
		padR = bar.Right + 10
	}
	return ui.Column(c).Fill().Background(p.Canvas).Children(func() {
		ui.Row(c).
			Height(topH).
			Padding(0, padR, 0, padL).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(12).
			Background(p.Topbar).
			BorderWidth(0, 0, 1, 0).
			BorderColor(p.Divider).
			Shrink(0).
			DragWindow().
			Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).Shrink(1).Children(func() {
					logo := cfg.LogoIcon
					if logo == nil {
						logo = IconSparkles
					}
					ui.Box(c).
						Size(30, 30).
						Radius(9).
						Gradient(p.BrandStart, p.BrandEnd, 135).
						Shadow(0, 4, 12, 0, p.ShadowBrand).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Icon(c, logo).Size(16, 16).TextColor(ui.Hex("#ffffff"))
						})
					ui.Text(c, cfg.Title).FontSize(14.5).FontWeight(700).LetterSpacing(-0.2).SingleLine().TextColor(p.Ink)
					if cfg.BadgeText != "" {
						Badge(c, p, cfg.BadgeText, ToneBrand)
					} else if cfg.Version != "" {
						Badge(c, p, "v"+strings.TrimPrefix(cfg.Version, "v"), ToneNeutral)
					}
					if cfg.Subtitle != "" {
						ui.Text(c, cfg.Subtitle).FontSize(12).SingleLine().Ellipsis("…").TextColor(p.Muted)
					}
				})

				ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					if cfg.TopActions != nil {
						cfg.TopActions()
					}
					if cfg.StatusText != "" {
						tone := cfg.StatusTone
						if tone == "" {
							tone = ToneSuccess
						}
						if cfg.StatusBusy {
							tone = ToneBrand
						}
						StatusPill(c, p, cfg.StatusText, tone)
					}
					if cfg.OnToggleTheme != nil {
						icon := IconMoon
						if p.Dark {
							icon = IconSun
						}
						CircleIconBtn(c, p, icon, cfg.OnToggleTheme)
					}
				})
			})

		ui.Row(c).Fill().Grow(1).Children(func() {
			ui.Column(c).
				Width(sbWidth).
				FillHeight().
				Padding(12, 10).
				Justify(ui.SpaceBetween).
				Background(p.Sidebar).
				BorderWidth(0, 1, 0, 0).
				BorderColor(p.Divider).
				Shrink(0).
				Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						lastSection := ""
						for idx, item := range cfg.NavItems {
							it := item
							if it.Section != "" && it.Section != lastSection {
								lastSection = it.Section
								topPad := float32(2)
								if idx > 0 {
									topPad = 12
								}
								ui.Box(c).Padding(topPad, 10, 4, 10).Children(func() {
									ui.Text(c, it.Section).FontSize(10.5).FontWeight(700).LetterSpacing(0.3).SingleLine().TextColor(p.Muted)
								})
							}
							active := cfg.Selected != nil && *cfg.Selected == it.ID
							bg := ui.Transparent
							fg := p.InkSecondary
							iconFg := p.Muted
							badgeFg := p.Muted
							badgeBg := p.Pill
							if active {
								bg = p.BrandSoft
								fg = p.Brand
								iconFg = p.Brand
								badgeFg = p.Brand
								badgeBg = p.Card
							}
							btn := ui.Box(c).
								Padding(9, 11).
								Radius(10).
								Background(bg).
								Cursor(ui.CursorPointer)
							if !active && btn.Hovered() {
								btn.Background(p.Hover)
							}
							btn.Children(func() {
								ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(9).Grow(1).Children(func() {
										if it.Icon != nil {
											ui.Icon(c, it.Icon).Size(15, 15).TextColor(iconFg).Shrink(0)
										}
										w := 500
										if active {
											w = 600
										}
										ui.Text(c, it.Label).FontSize(13).FontWeight(w).SingleLine().Ellipsis("…").TextColor(fg)
									})
									if it.Badge != "" {
										ui.Box(c).Padding(2, 7).Radius(99).Background(badgeBg).Shrink(0).Children(func() {
											ui.Text(c, it.Badge).FontSize(10.5).FontWeight(600).FontFeatures("tnum").SingleLine().TextColor(badgeFg)
										})
									}
								})
							})
							if btn.Clicked() && cfg.Selected != nil {
								*cfg.Selected = it.ID
							}
						}
					})

					if cfg.SidebarFooter != nil {
						ui.Box(c).Padding(4, 2, 0, 2).Children(cfg.SidebarFooter)
					}
				})

			ui.Column(c).Fill().Grow(1).Padding(16, 20).Gap(12).Background(p.Canvas).Children(content)
		})
	})
}

// CircleIconBtn renders a 32x32 circular topbar utility button.
func CircleIconBtn(c *ui.Context, p Palette, icon *ui.SVG, onClick func()) {
	btn := ui.Box(c).
		Size(32, 32).
		Radius(99).
		Background(p.Input).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if btn.Hovered() {
		btn.Background(p.Hover)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(15, 15).TextColor(p.InkSecondary)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

// StatusPill renders a rounded topbar status pill with a live colored indicator dot.
func StatusPill(c *ui.Context, p Palette, label string, tone Tone) {
	fg, bg := p.ToneColors(tone)
	ui.Row(c).
		Padding(6, 12).
		Radius(99).
		Background(bg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(6).
		Shrink(0).
		Children(func() {
			ui.Box(c).Size(7, 7).Radius(99).Background(fg).Shrink(0)
			ui.Text(c, label).FontSize(12).FontWeight(600).SingleLine().TextColor(p.Ink)
		})
}

// PageTitle renders a clean inner-view heading row with optional right-aligned actions.
func PageTitle(c *ui.Context, p Palette, title, subtitle string, rightActions func()) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, title).FontSize(17).FontWeight(700).LetterSpacing(-0.2).SingleLine().TextColor(p.Ink)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(12).SingleLine().Ellipsis("…").TextColor(p.Muted)
			}
		})
		if rightActions != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(rightActions)
		}
	})
}

// InfoCard renders a compact bordered status card ideal for sidebar footers.
func InfoCard(c *ui.Context, p Palette, tone Tone, icon *ui.SVG, title, desc string) {
	fg, _ := p.ToneColors(tone)
	ui.Box(c).
		Padding(11, 12).
		Radius(11).
		Background(p.Card).
		Border(1, p.Border).
		Shadow(0, 1, 4, 0, p.ShadowCard).
		Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if icon != nil {
						ui.Icon(c, icon).Size(13, 13).TextColor(fg).Shrink(0)
					}
					ui.Text(c, title).FontSize(11.5).FontWeight(700).SingleLine().Ellipsis("…").TextColor(fg)
				})
				if desc != "" {
					ui.Text(c, desc).FontSize(10.5).LineHeight(1.38).TextColor(p.Muted)
				}
			})
		})
}

// Banner renders a calm tinted inline notice bar.
func Banner(c *ui.Context, p Palette, tone Tone, badgeText, text string) {
	fg, bg := p.ToneColors(tone)
	ui.Box(c).Padding(8, 12).Radius(10).Background(bg).Border(1, p.Border).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if badgeText != "" {
				ui.Box(c).Padding(2, 7).Radius(99).Background(p.Card).Shrink(0).Children(func() {
					ui.Text(c, badgeText).FontSize(10.5).FontWeight(700).SingleLine().TextColor(fg)
				})
			}
			ui.Text(c, text).FontSize(12).SingleLine().Ellipsis("…").TextColor(p.Ink)
		})
	})
}

// SettingRow renders a horizontal setting item with label/description on the left and control on the right.
func SettingRow(c *ui.Context, p Palette, title, desc string, control func()) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Padding(10, 0).Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Ink)
			if desc != "" {
				ui.Text(c, desc).FontSize(11.5).TextColor(p.Muted)
			}
		})
		if control != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(control)
		}
	})
}

// Page renders a standalone full-window canvas for single-page tools.
func Page(c *ui.Context, p Palette, fn func()) ui.Element {
	return ui.Column(c).Fill().Padding(16, 18).Gap(12).Background(p.Canvas).Children(fn)
}

// Card renders an elevated surface card with a 1px hairline border and subtle shadow.
func Card(c *ui.Context, p Palette, padY, padX float32, fn func()) ui.Element {
	return ui.Box(c).
		Padding(padY, padX).
		Radius(14).
		Background(p.Card).
		Border(1, p.Border).
		Shadow(0, 2, 10, 0, p.ShadowCard).
		Children(fn)
}

// BrandBadge renders a 40x40 rounded gradient icon mark.
func BrandBadge(c *ui.Context, p Palette, icon *ui.SVG) {
	if icon == nil {
		icon = IconSparkles
	}
	ui.Box(c).
		Size(40, 40).
		Radius(11).
		Gradient(p.BrandStart, p.BrandEnd, 135).
		Shadow(0, 4, 12, 0, p.ShadowBrand).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Icon(c, icon).Size(20, 20).TextColor(ui.Hex("#ffffff"))
		})
}

// Badge renders a compact semantic pill badge.
func Badge(c *ui.Context, p Palette, text string, tone Tone) {
	fg, bg := p.ToneColors(tone)
	ui.Box(c).Padding(3, 9).Radius(99).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, text).FontSize(11).FontWeight(600).SingleLine().TextColor(fg)
	})
}

// DotBadge renders a semantic pill badge prefixed by a 6x6 status dot.
func DotBadge(c *ui.Context, p Palette, text string, tone Tone) {
	fg, bg := p.ToneColors(tone)
	ui.Box(c).Padding(3, 9).Radius(99).Background(bg).Shrink(0).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Box(c).Size(6, 6).Radius(99).Background(fg).Shrink(0)
			ui.Text(c, text).FontSize(11).FontWeight(600).SingleLine().TextColor(fg)
		})
	})
}

// HeaderRow renders a standardized tool title bar inside a card (for single-page tools).
func HeaderRow(c *ui.Context, p Palette, icon *ui.SVG, title, badgeText, subtitle string, rightActions func()) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(12).Grow(1).Children(func() {
			BrandBadge(c, p, icon)
			ui.Column(c).Gap(3).Grow(1).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, title).FontSize(17).FontWeight(700).LetterSpacing(-0.2).SingleLine().TextColor(p.Ink)
					if badgeText != "" {
						Badge(c, p, badgeText, ToneBrand)
					}
				})
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(12).SingleLine().Ellipsis("…").TextColor(p.Muted)
				}
			})
		})
		if rightActions != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(rightActions)
		}
	})
}

// KPICard renders a clean elevated metric card with a tinted icon well and tabular numerals.
func KPICard(c *ui.Context, p Palette, title, value, hint string, tone Tone, icon *ui.SVG) {
	fg, bg := p.ToneColors(tone)
	ui.Box(c).
		Grow(1).
		Padding(13, 16).
		Radius(13).
		Background(p.Card).
		Border(1, p.Border).
		Shadow(0, 2, 8, 0, p.ShadowCard).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Shrink(1).Children(func() {
					ui.Text(c, title).FontSize(11.5).FontWeight(600).SingleLine().Ellipsis("…").TextColor(p.Muted)
					ui.Text(c, value).FontSize(22).FontWeight(700).FontFeatures("tnum").SingleLine().Ellipsis("…").TextColor(fg)
					if hint != "" {
						ui.Text(c, hint).FontSize(10.5).SingleLine().Ellipsis("…").TextColor(p.Muted)
					}
				})
				if icon != nil {
					ui.Box(c).Size(36, 36).Radius(10).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
						ui.Icon(c, icon).Size(18, 18).TextColor(fg)
					})
				}
			})
		})
}

// FileTile renders an inviting click-to-select file slot with clear role badge and filename preview.
func FileTile(c *ui.Context, p Palette, roleLabel, fileLabel, hint string, picked bool, onClick func()) {
	bg := p.Subtle
	bdr := p.Border
	if picked {
		bg = p.BrandSoft
		bdr = p.BrandBorder
	}
	el := ui.Box(c).
		Grow(1).
		Padding(8, 11).
		Radius(11).
		Background(bg).
		Border(1, bdr).
		Cursor(ui.CursorPointer)
	if el.Hovered() {
		el.BorderColor(p.Brand)
	}
	el.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
			iconFg := p.Muted
			if picked {
				iconFg = p.Brand
			}
			ui.Box(c).Size(30, 30).Radius(8).Background(p.Card).Border(1, p.Border).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				ui.Icon(c, IconFile).Size(15, 15).TextColor(iconFg)
			})
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
					ui.Text(c, roleLabel).FontSize(10.5).FontWeight(600).SingleLine().TextColor(p.Muted)
					if hint != "" {
						ui.Box(c).Padding(1, 6).Radius(99).Background(p.Card).Border(1, p.Border).Shrink(0).Children(func() {
							ui.Text(c, hint).FontSize(9.5).FontWeight(600).SingleLine().TextColor(p.Brand)
						})
					}
				})
				ui.Text(c, fileLabel).FontSize(12).FontWeight(600).SingleLine().Ellipsis("…").TextColor(p.Ink)
			})
		})
	})
	if el.Clicked() && onClick != nil {
		onClick()
	}
}

// EmptyState renders a polished centered empty state inside data panels.
func EmptyState(c *ui.Context, p Palette, icon *ui.SVG, title, desc, actionLabel string, onAction func()) {
	if icon == nil {
		icon = IconInbox
	}
	ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Padding(24).Children(func() {
		ui.Box(c).Size(48, 48).Radius(14).Background(p.BrandSoft).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(22, 22).TextColor(p.Brand)
		})
		ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(p.Ink)
		if desc != "" {
			ui.Text(c, desc).FontSize(12).TextColor(p.Muted)
		}
		if actionLabel != "" && onAction != nil {
			ui.Box(c).MarginTop(4).Children(func() {
				if ui.Button(c, actionLabel).Clicked() {
					onAction()
				}
			})
		}
	})
}

// InspectorStrip renders a subtle bottom detail bar for the currently selected table row.
func InspectorStrip(c *ui.Context, p Palette, badgeText string, tone Tone, title, detail string) {
	ui.Box(c).Padding(9, 12).Radius(10).Background(p.Subtle).Border(1, p.Border).Children(func() {
		ui.Column(c).Gap(3).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				if badgeText != "" {
					DotBadge(c, p, badgeText, tone)
				}
				ui.Text(c, title).FontSize(12).FontWeight(700).SingleLine().Ellipsis("…").TextColor(p.Ink)
			})
			if detail != "" {
				ui.Text(c, detail).FontSize(11.5).TextColor(p.InkSecondary)
			}
		})
	})
}

// StatusBar renders a compact footer strip with a live colored indicator dot.
func StatusBar(c *ui.Context, p Palette, msg string, isErr bool, busy bool, rightMeta string) {
	dotCol := p.Success
	txtCol := p.Muted
	if isErr {
		dotCol = p.Danger
		txtCol = p.Danger
	} else if busy {
		dotCol = p.Brand
		txtCol = p.Brand
	}
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Padding(0, 2).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(7).Grow(1).Children(func() {
			ui.Box(c).Size(7, 7).Radius(99).Background(dotCol).Shrink(0)
			ui.Text(c, msg).FontSize(11.5).SingleLine().Ellipsis("…").TextColor(txtCol)
		})
		if rightMeta != "" {
			ui.Text(c, rightMeta).FontSize(11).FontFeatures("tnum").SingleLine().TextColor(p.Muted)
		}
	})
}
