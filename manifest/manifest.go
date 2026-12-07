package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const FileName = "toolhub.json"

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,47}$`)

type WindowConfig struct {
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	MinWidth        int    `json:"min_width,omitempty"`
	MinHeight       int    `json:"min_height,omitempty"`
	BackgroundColor string `json:"background_color,omitempty"`
	SingleInstance  bool   `json:"single_instance,omitempty"`
	RunAsAdmin      bool   `json:"run_as_admin,omitempty"`
}

type GoConfig struct {
	MainPkg string `json:"main_pkg,omitempty"`
	IconICO string `json:"icon_ico,omitempty"`
}

type WebConfig struct {
	Dir      string `json:"dir,omitempty"`
	Entry    string `json:"entry,omitempty"`
	BuildCmd string `json:"build_cmd,omitempty"`
}

// Manifest describes a ToolHub applet project (Go+MyGo desktop app or pure Web tool).
type Manifest struct {
	Schema    int          `json:"schema,omitempty"`
	Type      string       `json:"type"` // "go-web" | "go-native" | "web" | "generic"
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Version   string       `json:"version"`
	Category  string       `json:"category,omitempty"`
	Tags      []string     `json:"tags,omitempty"`
	Summary   string       `json:"summary,omitempty"`
	Notes     string       `json:"notes,omitempty"`
	Changelog string       `json:"changelog,omitempty"`
	Author           string       `json:"author,omitempty"`
	Visibility       string       `json:"visibility,omitempty"`     // optional: "restricted" | "confidential" | "public"
	RequireReview    bool         `json:"require_review,omitempty"` // optional: force manual admin approval
	RequiredRuntimes []string     `json:"required_runtimes,omitempty"`
	Window           WindowConfig `json:"window,omitempty"`
	Go        GoConfig     `json:"go,omitempty"`
	Web       WebConfig    `json:"web,omitempty"`
	Artifact  string       `json:"artifact,omitempty"` // optional prebuilt file path for "generic"
	Entry     string       `json:"entry,omitempty"`    // optional explicit entry for "generic"
}

func Load(dir string) (*Manifest, error) {
	p := filepath.Join(dir, FileName)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", p, err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", p, err)
	}
	m.Normalize()
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func Save(dir string, m *Manifest) error {
	m.Normalize()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, FileName), append(data, '\n'), 0o644)
}

func (m *Manifest) Normalize() {
	if m.Schema <= 0 {
		m.Schema = 1
	}
	m.Type = strings.ToLower(strings.TrimSpace(m.Type))
	m.ID = strings.ToLower(strings.TrimSpace(m.ID))
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Visibility = strings.ToLower(strings.TrimSpace(m.Visibility))
	if strings.TrimSpace(m.Category) == "" {
		m.Category = "通用工具"
	}
	if m.Type == "go-web" || m.Type == "go-native" {
		if strings.TrimSpace(m.Go.MainPkg) == "" {
			m.Go.MainPkg = "."
		}
	}
	if m.Type == "web" {
		if strings.TrimSpace(m.Web.Dir) == "" {
			m.Web.Dir = "."
		}
		if strings.TrimSpace(m.Web.Entry) == "" {
			m.Web.Entry = "index.html"
		}
	}
}

func (m *Manifest) Validate() error {
	switch m.Type {
	case "go-web", "go-native", "web", "generic":
	default:
		return fmt.Errorf("不支持的 type %q（可选: go-web / go-native / web / generic）", m.Type)
	}
	if !ValidateID(m.ID) {
		return fmt.Errorf("工具 id %q 无效：需为 2~48 位小写字母、数字、点、下划线或连字符，且以字母或数字开头", m.ID)
	}
	if m.Name == "" {
		return errors.New("toolhub.json 缺少 name 字段")
	}
	if m.Version == "" || len(m.Version) > 32 || strings.ContainsAny(m.Version, "/\\ \t\r\n") {
		return fmt.Errorf("无效的版本号 %q（示例: 1.0.0）", m.Version)
	}
	if m.Visibility != "" && !IsValidVisibility(m.Visibility) {
		return fmt.Errorf("无效的 visibility %q（可选: restricted / confidential / public）", m.Visibility)
	}
	return nil
}

// IsValidVisibility reports whether v is a supported ToolHub visibility tier.
func IsValidVisibility(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "restricted", "confidential", "public":
		return true
	default:
		return false
	}
}

// EffectiveVisibility returns the effective requested visibility, automatically
// promoting to "confidential" when tags include "高密级" or "confidential".
func (m *Manifest) EffectiveVisibility() string {
	for _, tag := range m.Tags {
		low := strings.ToLower(strings.TrimSpace(tag))
		if low == "高密级" || low == "confidential" {
			return "confidential"
		}
	}
	return strings.ToLower(strings.TrimSpace(m.Visibility))
}

func ValidateID(id string) bool {
	return idPattern.MatchString(strings.ToLower(strings.TrimSpace(id)))
}

// CompareVersion compares two semver-like strings. Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareVersion(a, b string) int {
	na := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(a), "v"), "V")
	nb := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(b), "v"), "V")
	if na == nb {
		return 0
	}
	pa := strings.Split(na, ".")
	pb := strings.Split(nb, ".")
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		ia, errA := leadingInt(sa)
		ib, errB := leadingInt(sb)
		if errA == nil && errB == nil {
			if ia > ib {
				return 1
			}
			if ia < ib {
				return -1
			}
			if sa != sb {
				if strconv.Itoa(ia) == sa {
					return 1
				}
				if strconv.Itoa(ib) == sb {
					return -1
				}
				return strings.Compare(sa, sb)
			}
			continue
		}
		if cmp := strings.Compare(sa, sb); cmp != 0 {
			return cmp
		}
	}
	return 0
}

func leadingInt(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, errors.New("not numeric")
	}
	return strconv.Atoi(s[:i])
}
