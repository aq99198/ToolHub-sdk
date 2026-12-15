package updater

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aq99198/ToolHub-sdk/bindiff"
	"github.com/aq99198/ToolHub-sdk/manifest"
)

const (
	// EnvWaitPID is passed to the newly launched executable after a self-update
	// so it waits cleanly for the previous instance to exit before acquiring the single-instance lock.
	EnvWaitPID = "TOOLHUB_WAIT_PID"

	// EnvUpdateURL / EnvUpdateToken / EnvUpdateSource allow overriding update settings in factory scripts.
	EnvUpdateURL    = "TOOLHUB_UPDATE_URL"
	EnvUpdateToken  = "TOOLHUB_UPDATE_TOKEN"
	EnvUpdateSource = "TOOLHUB_UPDATE_SOURCE"

	// DefaultConfigFileName is the sidecar JSON file placed next to the executable or in DataDir.
	DefaultConfigFileName = "update.json"
)

// Config defines how a standalone ToolHub applet discovers and downloads updates.
type Config struct {
	ToolID         string `json:"tool_id,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	// Source selects the update protocol:
	//   - "gateway":  ToolHub auth-gateway (<URL>/api/release/<tool_id>/latest?platform=...)
	//   - "manifest": Static HTTP/LAN JSON manifest (<URL> points directly to latest.json)
	//   - "github":   GitHub Releases API (<URL> is "owner/repo" or https://api.github.com/repos/owner/repo/releases/latest)
	// Leave empty to auto-detect from URL.
	Source           string `json:"source,omitempty"`
	URL              string `json:"url,omitempty"`
	Token            string `json:"token,omitempty"`
	Platform         string `json:"platform,omitempty"` // default: runtime.GOOS + "/" + runtime.GOARCH
	AutoCheckOnStart bool   `json:"auto_check_on_start,omitempty"`

	// ConfigPath specifies where user-edited update settings are persisted (optional).
	ConfigPath string `json:"-"`
	// CurrentExePath overrides os.Executable() (primarily for unit tests).
	CurrentExePath string `json:"-"`
	// HTTPClient allows injecting a custom HTTP client (e.g. proxy or unit tests).
	HTTPClient *http.Client `json:"-"`
	// CanRestart is an optional guard checked before applying an update (e.g. block while tests are running).
	CanRestart func() error `json:"-"`
	// BeforeRestart is called right before exiting the current process after the new binary is launched.
	BeforeRestart func() `json:"-"`
	// ExitFunc terminates the current process after spawning the updated binary (defaults to os.Exit(0)).
	ExitFunc func() `json:"-"`
}

// FileConfig is the JSON schema stored in sidecar update.json files.
type FileConfig struct {
	Source           string `json:"source,omitempty"`
	URL              string `json:"url,omitempty"`
	Token            string `json:"token,omitempty"`
	AutoCheckOnStart *bool  `json:"auto_check_on_start,omitempty"`
}

// PublicConfig is safe to expose to the frontend UI (never returns raw token plaintext).
type PublicConfig struct {
	ToolID           string `json:"tool_id"`
	CurrentVersion   string `json:"current_version"`
	Platform         string `json:"platform"`
	Source           string `json:"source"`
	URL              string `json:"url"`
	HasToken         bool   `json:"has_token"`
	TokenMasked      string `json:"token_masked,omitempty"`
	AutoCheckOnStart bool   `json:"auto_check_on_start"`
	Configured       bool   `json:"configured"`
	ConfigPath       string `json:"config_path,omitempty"`
}

// PatchInfo describes one binary delta hop (THDIFF01) transforming FromSHA256 into ToSHA256.
type PatchInfo struct {
	FromVersion string `json:"from_version"`
	FromSHA256  string `json:"from_sha256"`
	ToVersion   string `json:"to_version"`
	ToSHA256    string `json:"to_sha256"`
	URL         string `json:"url"`
	Size        int64  `json:"size"`
}

// ReleaseInfo describes a downloadable update artifact for the current platform.
type ReleaseInfo struct {
	ToolID      string      `json:"tool_id,omitempty"`
	Platform    string      `json:"platform,omitempty"`
	Version     string      `json:"version"`
	Changelog   string      `json:"changelog,omitempty"`
	Notes       string      `json:"notes,omitempty"`
	URL         string      `json:"url"`
	GzipURL     string      `json:"gzip_url,omitempty"`
	Compression string      `json:"compression,omitempty"` // "" | "gzip"
	SHA256      string      `json:"sha256,omitempty"`      // hex SHA-256 of the uncompressed executable
	Size        int64       `json:"size,omitempty"`
	GzipSize    int64       `json:"gzip_size,omitempty"`
	Patches     []PatchInfo `json:"patches,omitempty"`
	UpdatedAt   string      `json:"updated_at,omitempty"`
}

// CheckResult is returned by Manager.Check.
type CheckResult struct {
	CurrentVersion string       `json:"current_version"`
	LatestVersion  string       `json:"latest_version"`
	HasUpdate      bool         `json:"has_update"`
	PatchAvailable bool         `json:"patch_available,omitempty"`
	PatchBytes     int64        `json:"patch_bytes,omitempty"`
	PatchHops      int          `json:"patch_hops,omitempty"`
	FullBytes      int64        `json:"full_bytes,omitempty"`
	Release        *ReleaseInfo `json:"release,omitempty"`
	CheckedAt      string       `json:"checked_at"`
	Source         string       `json:"source"`
	SourceURL      string       `json:"source_url"`
}

// Progress reports live state of an update check or download/install operation.
type Progress struct {
	Stage      string `json:"stage"` // idle | checking | downloading | extracting | verifying | applying | restarting | done | error
	Downloaded int64  `json:"downloaded,omitempty"`
	Total      int64  `json:"total,omitempty"`
	Percent    int    `json:"percent,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
}

// StatusSnapshot aggregates config, latest check result, and live progress for UI polling.
type StatusSnapshot struct {
	Config    PublicConfig `json:"config"`
	LastCheck *CheckResult `json:"last_check,omitempty"`
	Progress  Progress     `json:"progress"`
	Busy      bool         `json:"busy"`
}

// PreparedUpdate holds a verified new binary staged on disk, ready to atomically swap.
type PreparedUpdate struct {
	Release             ReleaseInfo
	CurrentExe          string
	NewPath             string
	OldPath             string
	UsedDelta           bool
	DeltaBytes          int64
	DeltaHops           int
	DeltaFallbackReason string
}

// Cleanup removes the staged temporary executable if the update is aborted before apply.
func (p *PreparedUpdate) Cleanup() {
	if p != nil && p.NewPath != "" {
		_ = os.Remove(p.NewPath)
	}
}

// Manager coordinates checking, downloading, verifying, and applying standalone self-updates.
type Manager struct {
	mu        sync.RWMutex
	cfg       Config
	lastCheck *CheckResult
	progress  Progress
	busy      bool
}

// NewManager constructs an update manager, merging sidecar update.json and environment overrides.
func NewManager(cfg Config) *Manager {
	cfg = normalizeConfig(cfg)
	// Load sidecar update.json next to executable or at cfg.ConfigPath (non-fatal if absent).
	if cfg.ConfigPath != "" {
		if fc, err := LoadConfigFile(cfg.ConfigPath); err == nil {
			mergeFileConfig(&cfg, fc)
		}
	}
	// Environment overrides have highest priority for CI/factory automation.
	if v := strings.TrimSpace(os.Getenv(EnvUpdateSource)); v != "" {
		cfg.Source = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv(EnvUpdateURL)); v != "" {
		cfg.URL = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvUpdateToken)); v != "" {
		cfg.Token = v
	}
	cfg = normalizeConfig(cfg)
	return &Manager{
		cfg:      cfg,
		progress: Progress{Stage: "idle"},
	}
}

// HandleStartupLifecycle should be called at standalone process startup:
// 1. If launched by a previous instance during self-update (TOOLHUB_WAIT_PID), waits for old PID to exit.
// 2. Cleans up any leftover *.old backup executables from prior upgrades.
func HandleStartupLifecycle() {
	if pidStr := strings.TrimSpace(os.Getenv(EnvWaitPID)); pidStr != "" {
		if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
			WaitForProcessExit(pid, 6*time.Second)
		}
		_ = os.Unsetenv(EnvWaitPID)
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		CleanupOldBinaries(exe)
	}
}

// LoadConfigFile reads a sidecar update.json file.
func LoadConfigFile(path string) (FileConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return FileConfig{}, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var fc FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return FileConfig{}, err
	}
	return fc, nil
}

// SaveConfigFile atomically writes a sidecar update.json file.
func SaveConfigFile(path string, fc FileConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(fc, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SetCanRestartGuard registers a runtime guard checked before applying an update
// (e.g. preventing restart while a hardware test or firmware flash is in progress).
func (m *Manager) SetCanRestartGuard(fn func() error) {
	m.mu.Lock()
	m.cfg.CanRestart = fn
	m.mu.Unlock()
}

// Status returns a thread-safe snapshot for UI rendering.
func (m *Manager) Status() StatusSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var chk *CheckResult
	if m.lastCheck != nil {
		cp := *m.lastCheck
		if m.lastCheck.Release != nil {
			rcp := *m.lastCheck.Release
			cp.Release = &rcp
		}
		chk = &cp
	}
	return StatusSnapshot{
		Config:    publicConfigOf(m.cfg),
		LastCheck: chk,
		Progress:  m.progress,
		Busy:      m.busy,
	}
}

// UpdateConfig updates runtime update source/URL/token and persists to ConfigPath if configured.
// If token is empty and clearToken is false, the existing token is preserved.
func (m *Manager) UpdateConfig(source, rawURL, token string, clearToken bool, autoCheck *bool) (PublicConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		return publicConfigOf(m.cfg), errors.New("正在执行更新操作，请稍后再修改更新源配置")
	}
	m.cfg.Source = strings.ToLower(strings.TrimSpace(source))
	m.cfg.URL = strings.TrimSpace(rawURL)
	if clearToken {
		m.cfg.Token = ""
	} else if strings.TrimSpace(token) != "" {
		m.cfg.Token = strings.TrimSpace(token)
	}
	if autoCheck != nil {
		m.cfg.AutoCheckOnStart = *autoCheck
	}
	m.cfg = normalizeConfig(m.cfg)
	m.lastCheck = nil

	if m.cfg.ConfigPath != "" {
		ac := m.cfg.AutoCheckOnStart
		fc := FileConfig{
			Source:           m.cfg.Source,
			URL:              m.cfg.URL,
			Token:            m.cfg.Token,
			AutoCheckOnStart: &ac,
		}
		if err := SaveConfigFile(m.cfg.ConfigPath, fc); err != nil {
			return publicConfigOf(m.cfg), fmt.Errorf("保存更新配置失败: %w", err)
		}
	}
	return publicConfigOf(m.cfg), nil
}

// Check queries the configured update source and compares against CurrentVersion.
func (m *Manager) Check(ctx context.Context) (*CheckResult, error) {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return nil, errors.New("当前已有检查或更新任务正在进行中")
	}
	cfg := m.cfg
	if strings.TrimSpace(cfg.URL) == "" {
		m.mu.Unlock()
		return nil, errors.New("尚未配置更新源地址（请配置 ToolHub 网关地址、局域网清单 URL 或 GitHub 仓库）")
	}
	m.busy = true
	m.progress = Progress{Stage: "checking", Message: "正在检查最新版本..."}
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.busy = false
		m.mu.Unlock()
	}()

	rel, effectiveSource, err := fetchLatestRelease(ctx, cfg)
	if err != nil {
		m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: "检查更新失败"})
		return nil, err
	}

	hasUpdate := manifest.CompareVersion(rel.Version, cfg.CurrentVersion) > 0
	fullBytes := rel.GzipSize
	if fullBytes <= 0 {
		fullBytes = rel.Size
	}
	res := &CheckResult{
		CurrentVersion: cfg.CurrentVersion,
		LatestVersion:  rel.Version,
		HasUpdate:      hasUpdate,
		FullBytes:      fullBytes,
		Release:        rel,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
		Source:         effectiveSource,
		SourceURL:      cfg.URL,
	}

	// Probe whether a fast binary delta patch chain is available from the running executable.
	if hasUpdate && len(rel.Patches) > 0 && rel.SHA256 != "" {
		exePath := resolveCurrentExe(cfg.CurrentExePath)
		if exePath != "" {
			if curSHA, shaErr := FileSHA256(exePath); shaErr == nil {
				maxBudget := deltaBudgetBytes(*rel)
				if chain, totalBytes := FindPatchChain(curSHA, rel.SHA256, rel.Patches, maxBudget); len(chain) > 0 {
					res.PatchAvailable = true
					res.PatchBytes = totalBytes
					res.PatchHops = len(chain)
				}
			}
		}
	}

	m.mu.Lock()
	m.lastCheck = res
	if hasUpdate {
		if res.PatchAvailable {
			m.progress = Progress{Stage: "idle", Message: fmt.Sprintf("发现新版本 v%s（差分增量包 %s）", rel.Version, formatBytes(res.PatchBytes))}
		} else {
			m.progress = Progress{Stage: "idle", Message: fmt.Sprintf("发现新版本 v%s", rel.Version)}
		}
	} else {
		m.progress = Progress{Stage: "idle", Message: fmt.Sprintf("当前已是最新版本 (v%s)", cfg.CurrentVersion)}
	}
	m.mu.Unlock()
	return res, nil
}

// Prepare downloads (preferring binary delta patch chain when eligible, falling back to full gzip/raw),
// decompresses, and verifies the target release into <currentExe>.new.
func (m *Manager) Prepare(ctx context.Context, rel ReleaseInfo, exePath string) (*PreparedUpdate, error) {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	if exePath == "" {
		exePath = resolveCurrentExe(cfg.CurrentExePath)
		if exePath == "" {
			return nil, errors.New("获取当前程序路径失败")
		}
	}

	tmpDir, err := os.MkdirTemp(filepath.Dir(exePath), ".toolhub-upd-*")
	if err != nil {
		return nil, fmt.Errorf("当前程序目录不可写，无法执行自更新: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	newPath := exePath + ".new"
	_ = os.Remove(newPath)

	// Fast path: try single-hop or multi-hop binary delta patch chain first.
	usedDelta := false
	var deltaBytes int64
	deltaHops := 0
	var deltaFallbackErr string
	if len(rel.Patches) > 0 && strings.TrimSpace(rel.SHA256) != "" {
		if curSHA, shaErr := FileSHA256(exePath); shaErr == nil {
			maxBudget := deltaBudgetBytes(rel)
			if chain, totalBytes := FindPatchChain(curSHA, rel.SHA256, rel.Patches, maxBudget); len(chain) > 0 {
				if err := m.applyPatchChain(ctx, cfg, exePath, tmpDir, newPath, rel.SHA256, chain, totalBytes); err == nil {
					usedDelta = true
					deltaBytes = totalBytes
					deltaHops = len(chain)
				} else {
					deltaFallbackErr = err.Error()
					_ = os.Remove(newPath)
				}
			}
		}
	}

	if !usedDelta {
		dlURL := strings.TrimSpace(rel.GzipURL)
		dlSize := rel.GzipSize
		isGzip := dlURL != ""
		if dlURL == "" {
			dlURL = strings.TrimSpace(rel.URL)
			dlSize = rel.Size
			isGzip = strings.EqualFold(rel.Compression, "gzip") || strings.HasSuffix(strings.ToLower(stripQuery(dlURL)), ".gz")
		}
		if dlURL == "" {
			return nil, errors.New("更新清单缺少有效的下载地址")
		}
		// Resolve relative URLs against cfg.URL when applicable.
		dlURL = resolveDownloadURL(cfg.URL, dlURL)

		rawName := "payload.bin"
		lowURL := strings.ToLower(stripQuery(dlURL))
		isZip := strings.HasSuffix(lowURL, ".zip")
		if isGzip {
			rawName = "payload.gz"
		} else if isZip {
			rawName = "payload.zip"
		}
		dlPath := filepath.Join(tmpDir, rawName)

		m.setProgress(Progress{Stage: "downloading", Total: dlSize, Message: fmt.Sprintf("正在下载全量包 v%s...", rel.Version)})
		if err := m.downloadFile(ctx, cfg, dlURL, dlPath, dlSize); err != nil {
			return nil, err
		}

		switch {
		case isGzip:
			m.setProgress(Progress{Stage: "extracting", Percent: 100, Message: "正在解压安装包..."})
			if err := gunzipToFile(dlPath, newPath); err != nil {
				_ = os.Remove(newPath)
				return nil, fmt.Errorf("解压 gzip 更新包失败: %w", err)
			}
		case isZip:
			m.setProgress(Progress{Stage: "extracting", Percent: 100, Message: "正在解压 zip 更新包..."})
			if err := extractSingleExeFromZip(dlPath, filepath.Base(exePath), newPath); err != nil {
				_ = os.Remove(newPath)
				return nil, fmt.Errorf("解压 zip 更新包失败: %w", err)
			}
		default:
			if err := copyFile(dlPath, newPath, 0o755); err != nil {
				_ = os.Remove(newPath)
				return nil, fmt.Errorf("写入更新文件失败: %w", err)
			}
		}
	}

	if expected := strings.TrimSpace(rel.SHA256); expected != "" {
		m.setProgress(Progress{Stage: "verifying", Percent: 100, Message: "正在校验 SHA-256 完整性..."})
		actual, err := FileSHA256(newPath)
		if err != nil {
			_ = os.Remove(newPath)
			return nil, fmt.Errorf("计算 SHA-256 失败: %w", err)
		}
		if !strings.EqualFold(actual, expected) {
			_ = os.Remove(newPath)
			return nil, fmt.Errorf("更新包 SHA-256 校验失败（期望 %s，实际 %s）", expected, actual)
		}
	}

	if runtime.GOOS != "windows" {
		_ = os.Chmod(newPath, 0o755)
	}

	return &PreparedUpdate{
		Release:             rel,
		CurrentExe:          exePath,
		NewPath:             newPath,
		OldPath:             exePath + ".old",
		UsedDelta:           usedDelta,
		DeltaBytes:          deltaBytes,
		DeltaHops:           deltaHops,
		DeltaFallbackReason: deltaFallbackErr,
	}, nil
}

// FindPatchChain finds the smallest-byte chain (up to 8 hops) of adjacent THDIFF01 patches
// transforming currentSHA into targetSHA. When maxTotalBytes > 0, returns nil if the
// combined patch size meets or exceeds maxTotalBytes (caller should fall back to full download).
func FindPatchChain(currentSHA, targetSHA string, patches []PatchInfo, maxTotalBytes int64) ([]PatchInfo, int64) {
	src := strings.ToLower(strings.TrimSpace(currentSHA))
	dst := strings.ToLower(strings.TrimSpace(targetSHA))
	if src == "" || dst == "" || src == dst || len(patches) == 0 {
		return nil, 0
	}

	type edge struct {
		meta PatchInfo
		to   string
	}
	adj := make(map[string][]edge)
	for _, p := range patches {
		from := strings.ToLower(strings.TrimSpace(p.FromSHA256))
		to := strings.ToLower(strings.TrimSpace(p.ToSHA256))
		if to == "" {
			to = dst
		}
		if from == "" || to == "" || from == to || strings.TrimSpace(p.URL) == "" {
			continue
		}
		adj[from] = append(adj[from], edge{meta: p, to: to})
	}

	const maxHops = 8
	type pathState struct {
		node  string
		chain []PatchInfo
		bytes int64
	}
	queue := []pathState{{node: src}}
	bestCost := map[string]int64{src: 0}

	var bestChain []PatchInfo
	var bestBytes int64

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if len(cur.chain) >= maxHops {
			continue
		}
		for _, e := range adj[cur.node] {
			nextBytes := cur.bytes + e.meta.Size
			if maxTotalBytes > 0 && nextBytes >= maxTotalBytes {
				continue
			}
			if prev, ok := bestCost[e.to]; ok && prev <= nextBytes {
				continue
			}
			bestCost[e.to] = nextBytes
			nextChain := make([]PatchInfo, len(cur.chain)+1)
			copy(nextChain, cur.chain)
			nextChain[len(cur.chain)] = e.meta
			if e.to == dst {
				if bestChain == nil || nextBytes < bestBytes {
					bestChain = nextChain
					bestBytes = nextBytes
				}
				continue
			}
			queue = append(queue, pathState{node: e.to, chain: nextChain, bytes: nextBytes})
		}
	}
	return bestChain, bestBytes
}

func (m *Manager) applyPatchChain(ctx context.Context, cfg Config, baseExePath, tmpDir, dstPath, targetSHA string, chain []PatchInfo, totalBytes int64) error {
	patchFiles := make([]string, 0, len(chain))
	for i, p := range chain {
		pf := filepath.Join(tmpDir, fmt.Sprintf("hop-%d.patch", i))
		patchURL := resolveDownloadURL(cfg.URL, strings.TrimSpace(p.URL))
		m.setProgress(Progress{
			Stage:   "downloading",
			Total:   totalBytes,
			Message: fmt.Sprintf("正在下载差分补丁 (%d/%d, %s)...", i+1, len(chain), formatBytes(totalBytes)),
		})
		if err := m.downloadFile(ctx, cfg, patchURL, pf, p.Size); err != nil {
			return err
		}
		patchFiles = append(patchFiles, pf)
	}

	m.setProgress(Progress{Stage: "extracting", Percent: 100, Message: fmt.Sprintf("正在应用 %d 跳二进制差分补丁...", len(chain))})
	curInput := baseExePath
	for i, pf := range patchFiles {
		var nextOut string
		if i == len(patchFiles)-1 {
			nextOut = dstPath
		} else {
			nextOut = filepath.Join(tmpDir, fmt.Sprintf("stage-%d.bin", i))
		}
		if err := bindiff.PatchFile(curInput, pf, nextOut); err != nil {
			return fmt.Errorf("应用第 %d 跳差分补丁失败: %w", i+1, err)
		}
		curInput = nextOut
	}

	if targetSHA != "" {
		actual, err := FileSHA256(dstPath)
		if err != nil {
			return err
		}
		if !strings.EqualFold(actual, strings.TrimSpace(targetSHA)) {
			return errors.New("差分合成后目标文件 SHA-256 不匹配")
		}
	}
	return nil
}

func resolveCurrentExe(override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

func deltaBudgetBytes(rel ReleaseInfo) int64 {
	if rel.GzipSize > 0 {
		return rel.GzipSize * 70 / 100
	}
	if rel.Size > 0 {
		return rel.Size * 70 / 100
	}
	return 0
}

func formatBytes(n int64) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%d B", n)
}

// SwapBinary atomically replaces CurrentExe with NewPath (with rollback on error).
func (p *PreparedUpdate) SwapBinary() (string, error) {
	if p == nil || p.NewPath == "" || p.CurrentExe == "" {
		return "", errors.New("未找到已就绪的新版本文件")
	}
	backupPath, err := moveAsideForSelfUpdate(p.CurrentExe, p.OldPath)
	if err != nil {
		_ = os.Remove(p.NewPath)
		return "", fmt.Errorf("备份当前程序失败: %w", err)
	}
	if err := os.Rename(p.NewPath, p.CurrentExe); err != nil {
		if backupPath != "" {
			_ = os.Rename(backupPath, p.CurrentExe)
		}
		return "", fmt.Errorf("替换可执行文件失败: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(p.CurrentExe, 0o755)
		if backupPath != "" {
			_ = os.Remove(backupPath)
			backupPath = ""
		}
	}
	return backupPath, nil
}

// ApplyAndRestart checks (if needed), downloads, verifies, atomically swaps the running binary,
// launches the updated executable with TOOLHUB_WAIT_PID, and triggers process exit.
func (m *Manager) ApplyAndRestart(ctx context.Context) error {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return errors.New("当前已有更新任务正在进行中")
	}
	cfg := m.cfg
	cached := m.lastCheck
	m.busy = true
	m.mu.Unlock()

	keepBusy := false
	defer func() {
		if !keepBusy {
			m.mu.Lock()
			m.busy = false
			m.mu.Unlock()
		}
	}()

	if cfg.CanRestart != nil {
		if err := cfg.CanRestart(); err != nil {
			m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: err.Error()})
			return err
		}
	}

	var rel *ReleaseInfo
	if cached != nil && cached.HasUpdate && cached.Release != nil {
		rel = cached.Release
	} else {
		m.setProgress(Progress{Stage: "checking", Message: "正在获取最新版本信息..."})
		fetched, _, err := fetchLatestRelease(ctx, cfg)
		if err != nil {
			m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: "获取最新版本失败"})
			return err
		}
		if manifest.CompareVersion(fetched.Version, cfg.CurrentVersion) <= 0 {
			m.setProgress(Progress{Stage: "idle", Message: fmt.Sprintf("当前已是最新版本 (v%s)", cfg.CurrentVersion)})
			return fmt.Errorf("当前已是最新版本 (v%s)", cfg.CurrentVersion)
		}
		rel = fetched
	}

	prep, err := m.Prepare(ctx, *rel, "")
	if err != nil {
		m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: "准备更新失败"})
		return err
	}

	// Re-check CanRestart right before destructive swap (a test may have started during download).
	if cfg.CanRestart != nil {
		if err := cfg.CanRestart(); err != nil {
			prep.Cleanup()
			m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: err.Error()})
			return err
		}
	}

	m.setProgress(Progress{Stage: "applying", Percent: 100, Message: "正在原子替换程序文件..."})
	if _, err := prep.SwapBinary(); err != nil {
		m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: "替换程序失败"})
		return err
	}

	m.setProgress(Progress{Stage: "restarting", Percent: 100, Message: fmt.Sprintf("v%s 已就绪，正在重启...", rel.Version)})
	if err := launchUpdatedExecutable(prep.CurrentExe); err != nil {
		m.setProgress(Progress{Stage: "error", Error: err.Error(), Message: "自动重启失败"})
		return err
	}

	keepBusy = true
	go func() {
		// Give the HTTP response a brief moment to flush back to the WebView/browser UI.
		time.Sleep(350 * time.Millisecond)
		if cfg.BeforeRestart != nil {
			cfg.BeforeRestart()
		}
		if cfg.ExitFunc != nil {
			cfg.ExitFunc()
		} else {
			os.Exit(0)
		}
	}()
	return nil
}

func (m *Manager) setProgress(p Progress) {
	m.mu.Lock()
	m.progress = p
	m.mu.Unlock()
}

func (m *Manager) downloadFile(ctx context.Context, cfg Config, dlURL, dest string, expectedSize int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	if cfg.Token != "" && shouldAttachToken(cfg.URL, dlURL) {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	req.Header.Set("User-Agent", fmt.Sprintf("ToolHub-Updater/%s (%s)", cfg.CurrentVersion, cfg.Platform))

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("下载更新包返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 32*1024)
	var downloaded int64
	lastReport := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			downloaded += int64(n)
			if time.Since(lastReport) >= 120*time.Millisecond || rerr == io.EOF {
				pct := 0
				if total > 0 {
					pct = int(downloaded * 100 / total)
					if pct > 100 {
						pct = 100
					}
				}
				m.setProgress(Progress{
					Stage:      "downloading",
					Downloaded: downloaded,
					Total:      total,
					Percent:    pct,
					Message:    fmt.Sprintf("正在下载更新包 (%d%%)...", pct),
				})
				lastReport = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("读取更新包中断: %w", rerr)
		}
	}
	return f.Sync()
}

func fetchLatestRelease(ctx context.Context, cfg Config) (*ReleaseInfo, string, error) {
	source := detectSource(cfg.Source, cfg.URL)
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	switch source {
	case "gateway":
		rel, err := fetchFromGateway(ctx, client, cfg)
		return rel, source, err
	case "github":
		rel, err := fetchFromGitHub(ctx, client, cfg)
		return rel, source, err
	default:
		rel, err := fetchFromManifest(ctx, client, cfg)
		return rel, "manifest", err
	}
}

func fetchFromGateway(ctx context.Context, client *http.Client, cfg Config) (*ReleaseInfo, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	endpoint := fmt.Sprintf("%s/api/release/%s/latest?platform=%s",
		base, url.PathEscape(cfg.ToolID), url.QueryEscape(cfg.Platform))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 ToolHub 网关失败: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var errObj struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errObj)
		if errObj.Error != "" {
			return nil, fmt.Errorf("网关拒绝请求 (%d): %s", resp.StatusCode, errObj.Error)
		}
		return nil, fmt.Errorf("网关返回 HTTP %d", resp.StatusCode)
	}

	var rel ReleaseInfo
	if err := json.Unmarshal(raw, &rel); err != nil {
		return nil, fmt.Errorf("解析网关版本响应失败: %w", err)
	}
	if strings.TrimSpace(rel.Version) == "" {
		return nil, errors.New("网关返回的版本信息缺少 version 字段")
	}
	return &rel, nil
}

// staticManifest supports either a direct ReleaseInfo JSON or a multi-platform map:
// { "version": "0.4.0", "changelog": "...", "platforms": { "windows/amd64": { "url": "...", "sha256": "..." } } }
type staticManifest struct {
	ReleaseInfo
	Platforms map[string]ReleaseInfo `json:"platforms,omitempty"`
}

func fetchFromManifest(ctx context.Context, client *http.Client, cfg Config) (*ReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(cfg.URL), nil)
	if err != nil {
		return nil, err
	}
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取静态更新清单失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("更新清单返回 HTTP %d", resp.StatusCode)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var sm staticManifest
	if err := json.Unmarshal(raw, &sm); err != nil {
		return nil, fmt.Errorf("解析更新清单 JSON 失败: %w", err)
	}
	if len(sm.Platforms) > 0 {
		slot, ok := sm.Platforms[cfg.Platform]
		if !ok {
			return nil, fmt.Errorf("更新清单未包含当前平台 (%s) 的发布包", cfg.Platform)
		}
		if slot.Version == "" {
			slot.Version = sm.Version
		}
		if slot.Changelog == "" {
			slot.Changelog = sm.Changelog
		}
		if slot.Notes == "" {
			slot.Notes = sm.Notes
		}
		if slot.UpdatedAt == "" {
			slot.UpdatedAt = sm.UpdatedAt
		}
		slot.Platform = cfg.Platform
		if slot.Version == "" {
			return nil, errors.New("更新清单缺少 version 字段")
		}
		return &slot, nil
	}
	if strings.TrimSpace(sm.Version) == "" {
		return nil, errors.New("更新清单缺少 version 字段")
	}
	rel := sm.ReleaseInfo
	if rel.Platform == "" {
		rel.Platform = cfg.Platform
	}
	return &rel, nil
}

func fetchFromGitHub(ctx context.Context, client *http.Client, cfg Config) (*ReleaseInfo, error) {
	apiURL := strings.TrimSpace(cfg.URL)
	if !strings.HasPrefix(strings.ToLower(apiURL), "http://") && !strings.HasPrefix(strings.ToLower(apiURL), "https://") {
		repo := strings.Trim(apiURL, "/")
		apiURL = fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ToolHub-Updater")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询 GitHub Releases 失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	var gh struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &gh); err != nil {
		return nil, fmt.Errorf("解析 GitHub Release 失败: %w", err)
	}
	ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v"), "V")
	if ver == "" {
		return nil, errors.New("GitHub Release 缺少 tag_name")
	}
	goos, goarch, _ := manifest.ParsePlatform(cfg.Platform)
	var chosenName, chosenURL string
	var chosenSize int64
	for _, a := range gh.Assets {
		low := strings.ToLower(a.Name)
		if strings.HasSuffix(low, ".sha256") || strings.HasSuffix(low, ".sig") || strings.HasSuffix(low, ".txt") {
			continue
		}
		if goos == "windows" && (strings.HasSuffix(low, ".exe.gz") || strings.HasSuffix(low, ".exe")) {
			chosenName, chosenURL, chosenSize = a.Name, a.BrowserDownloadURL, a.Size
			if strings.Contains(low, goarch) || strings.HasSuffix(low, ".exe.gz") {
				break
			}
		} else if goos != "windows" && strings.Contains(low, goos) && strings.Contains(low, goarch) {
			chosenName, chosenURL, chosenSize = a.Name, a.BrowserDownloadURL, a.Size
			break
		}
	}
	if chosenURL == "" {
		return nil, fmt.Errorf("GitHub Release v%s 未找到适配 %s 的可下载产物", ver, cfg.Platform)
	}
	rel := &ReleaseInfo{
		ToolID:    cfg.ToolID,
		Platform:  cfg.Platform,
		Version:   ver,
		Changelog: strings.TrimSpace(gh.Body),
		URL:       chosenURL,
		Size:      chosenSize,
		UpdatedAt: gh.PublishedAt,
	}
	if strings.HasSuffix(strings.ToLower(chosenName), ".gz") {
		rel.Compression = "gzip"
		rel.GzipURL = chosenURL
		rel.GzipSize = chosenSize
	}
	return rel, nil
}

func launchUpdatedExecutable(exePath string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		if appBundle := findMacAppBundle(exePath); appBundle != "" {
			_ = exec.Command("codesign", "--force", "--deep", "--sign", "-", appBundle).Run()
			cmd = exec.Command("open", "-n", appBundle)
		}
	}
	if cmd == nil {
		args := []string{}
		if len(os.Args) > 1 {
			args = os.Args[1:]
		}
		cmd = exec.Command(exePath, args...)
		cmd.Dir = filepath.Dir(exePath)
	}
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", EnvWaitPID, os.Getpid()))
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("新版本已替换，但自动重启失败，请手动重新打开: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func findMacAppBundle(exePath string) string {
	dir := filepath.Dir(exePath)
	if filepath.Base(dir) != "MacOS" {
		return ""
	}
	contents := filepath.Dir(dir)
	if filepath.Base(contents) != "Contents" {
		return ""
	}
	appDir := filepath.Dir(contents)
	if strings.HasSuffix(strings.ToLower(appDir), ".app") {
		return appDir
	}
	return ""
}

func moveAsideForSelfUpdate(currentExe, preferredOld string) (string, error) {
	if _, err := os.Stat(currentExe); os.IsNotExist(err) {
		return "", nil
	}
	if preferredOld != "" {
		_ = os.Remove(preferredOld)
		if _, err := os.Stat(preferredOld); os.IsNotExist(err) {
			if err := os.Rename(currentExe, preferredOld); err == nil {
				return preferredOld, nil
			}
		}
	}
	uniqueOld := fmt.Sprintf("%s.%d.old", currentExe, time.Now().UnixNano())
	if err := os.Rename(currentExe, uniqueOld); err != nil {
		return "", err
	}
	return uniqueOld, nil
}

// CleanupOldBinaries removes leftover *.old files next to the running executable.
func CleanupOldBinaries(exePath string) {
	if exePath == "" {
		return
	}
	dir := filepath.Dir(exePath)
	base := filepath.Base(exePath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == base+".old" || (strings.HasPrefix(name, base+".") && strings.HasSuffix(name, ".old")) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// FileSHA256 returns the lowercase hex SHA-256 digest of a file.
func FileSHA256(path string) (string, error) {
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

func gunzipToFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer gz.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, gz); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func extractSingleExeFromZip(zipPath, expectedBase, dst string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	var chosen *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		if strings.EqualFold(base, expectedBase) {
			chosen = f
			break
		}
		if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(base), ".exe") && chosen == nil {
			chosen = f
		}
	}
	if chosen == nil {
		return fmt.Errorf("压缩包中未找到可执行文件 (%s)", expectedBase)
	}
	rc, err := chosen.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func normalizeConfig(cfg Config) Config {
	cfg.ToolID = strings.TrimSpace(cfg.ToolID)
	cfg.CurrentVersion = strings.TrimSpace(cfg.CurrentVersion)
	if cfg.CurrentVersion == "" {
		cfg.CurrentVersion = "0.1.0"
	}
	cfg.Platform = strings.ToLower(strings.TrimSpace(cfg.Platform))
	if cfg.Platform == "" {
		cfg.Platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	cfg.Source = detectSource(cfg.Source, cfg.URL)
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Token = strings.TrimSpace(cfg.Token)
	return cfg
}

func mergeFileConfig(cfg *Config, fc FileConfig) {
	if s := strings.TrimSpace(fc.Source); s != "" {
		cfg.Source = strings.ToLower(s)
	}
	if u := strings.TrimSpace(fc.URL); u != "" {
		cfg.URL = u
	}
	if t := strings.TrimSpace(fc.Token); t != "" {
		cfg.Token = t
	}
	if fc.AutoCheckOnStart != nil {
		cfg.AutoCheckOnStart = *fc.AutoCheckOnStart
	}
}

func detectSource(explicit, rawURL string) string {
	s := strings.ToLower(strings.TrimSpace(explicit))
	if s == "gateway" || s == "manifest" || s == "github" {
		return s
	}
	u := strings.ToLower(strings.TrimSpace(rawURL))
	if u == "" {
		return "gateway"
	}
	if strings.HasPrefix(u, "https://api.github.com/repos/") || (!strings.Contains(u, "://") && strings.Count(strings.Trim(u, "/"), "/") == 1) {
		return "github"
	}
	if strings.HasSuffix(stripQuery(u), ".json") {
		return "manifest"
	}
	return "gateway"
}

func publicConfigOf(cfg Config) PublicConfig {
	return PublicConfig{
		ToolID:           cfg.ToolID,
		CurrentVersion:   cfg.CurrentVersion,
		Platform:         cfg.Platform,
		Source:           cfg.Source,
		URL:              cfg.URL,
		HasToken:         cfg.Token != "",
		TokenMasked:      maskToken(cfg.Token),
		AutoCheckOnStart: cfg.AutoCheckOnStart,
		Configured:       strings.TrimSpace(cfg.URL) != "",
		ConfigPath:       cfg.ConfigPath,
	}
}

func maskToken(tok string) string {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return ""
	}
	if len(tok) <= 10 {
		return "***"
	}
	return tok[:6] + "…" + tok[len(tok)-4:]
}

func stripQuery(raw string) string {
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		return raw[:i]
	}
	return raw
}

func resolveDownloadURL(baseURL, target string) string {
	if strings.HasPrefix(strings.ToLower(target), "http://") || strings.HasPrefix(strings.ToLower(target), "https://") {
		return target
	}
	bu, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return target
	}
	tu, err := url.Parse(target)
	if err != nil {
		return target
	}
	return bu.ResolveReference(tu).String()
}

func shouldAttachToken(cfgURL, dlURL string) bool {
	u1, err1 := url.Parse(strings.TrimSpace(cfgURL))
	u2, err2 := url.Parse(strings.TrimSpace(dlURL))
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(u1.Host, u2.Host)
}
