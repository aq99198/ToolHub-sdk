package applet

// ThemeCSS returns the built-in ToolHub light/neutral CSS variables stylesheet served at /_framework/theme.css.
func ThemeCSS() string {
	return frameworkThemeCSS
}

const frameworkThemeCSS = `:root {
  --th-bg: #f8fafc;
  --th-surface: #ffffff;
  --th-border: #e2e8f0;
  --th-ink: #0f172a;
  --th-muted: #64748b;
  --th-accent: #2563eb;
  --th-accent-hover: #1d4ed8;
  --th-danger: #dc2626;
  --th-ok: #16a34a;
  --th-radius: 10px;
}

* { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  background: var(--th-bg);
  color: var(--th-ink);
  font-family: "Segoe UI", "Microsoft YaHei UI", system-ui, -apple-system, sans-serif;
  font-size: 13.5px;
  line-height: 1.5;
}
`
