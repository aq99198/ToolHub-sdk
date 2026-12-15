package hostapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	EnvHostURL    = "TOOLHUB_HOST_URL"
	EnvHostToken  = "TOOLHUB_HOST_TOKEN"
	EnvAppID      = "TOOLHUB_APP_ID"
	EnvSSOTicket  = "TOOLHUB_SSO_TICKET"
	EnvGatewayURL = "TOOLHUB_GATEWAY_URL"

	hostTokenHeader = "X-ToolHub-Host-Token"
	ssoTicketHeader = "X-ToolHub-SSO-Ticket"
)

// ErrNotHosted is returned by host-only operations (like listing/opening other ToolHub apps
// or controlling the ToolHub main window) when the applet is running standalone outside ToolHub.
var ErrNotHosted = errors.New("当前程序处于独立运行模式（未由 ToolHub 主程序拉起），该宿主协同接口不可用")

// Option configures a hostapi Client.
type Option func(*Client)

// WithFallbackDataDir sets the local directory used by DB when running standalone outside ToolHub.
func WithFallbackDataDir(dir string) Option {
	return func(c *Client) {
		c.fallbackDataDir = strings.TrimSpace(dir)
	}
}

// WithAppID sets the logical tool identifier when TOOLHUB_APP_ID is not present in environment.
func WithAppID(id string) Option {
	return func(c *Client) {
		if strings.TrimSpace(id) != "" {
			c.appID = strings.TrimSpace(id)
		}
	}
}

// WithHTTPClient overrides the default HTTP client used to call the ToolHub host loopback API.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// Client is the Go-first ToolHub Host Runtime API client (analogous to uTools' host API,
// designed for Go + MyGo desktop applets with automatic standalone fallback).
type Client struct {
	baseURL         string
	token           string
	appID           string
	ssoTicket       string
	gatewayURL      string
	fallbackDataDir string
	httpClient      *http.Client
	localDB         *localKVStore

	Clipboard *ClipboardAPI
	DB        *DBAPI
	Dialog    *DialogAPI
	Shell     *ShellAPI
	Window    *WindowAPI
	Apps      *AppsAPI
	SSO       *SSOAPI
	CloudSync *CloudSyncAPI
}

// FromEnv builds a Host API client from ToolHub's injected process environment variables.
// It always returns a usable Client: when launched by ToolHub it talks to the host loopback
// runtime; when launched standalone it automatically falls back to local DB & native APIs.
func FromEnv(opts ...Option) *Client {
	c := New(
		os.Getenv(EnvHostURL),
		os.Getenv(EnvHostToken),
		opts...,
	)
	if id := strings.TrimSpace(os.Getenv(EnvAppID)); id != "" {
		c.appID = id
	}
	c.ssoTicket = strings.TrimSpace(os.Getenv(EnvSSOTicket))
	c.gatewayURL = strings.TrimRight(strings.TrimSpace(os.Getenv(EnvGatewayURL)), "/")
	return c
}

// New constructs a Client bound to an explicit host base URL and token.
func New(baseURL, token string, opts ...Option) *Client {
	c := &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.Clipboard = &ClipboardAPI{c: c}
	c.DB = &DBAPI{c: c}
	c.Dialog = &DialogAPI{c: c}
	c.Shell = &ShellAPI{c: c}
	c.Window = &WindowAPI{c: c}
	c.Apps = &AppsAPI{c: c}
	c.SSO = &SSOAPI{c: c}
	c.CloudSync = &CloudSyncAPI{c: c}
	return c
}

// Connected reports whether the process has valid ToolHub Host API credentials injected.
func (c *Client) Connected() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

// AppID returns the current applet identifier.
func (c *Client) AppID() string {
	if c == nil {
		return ""
	}
	return c.appID
}

// SetFallbackDataDir updates the local directory used for standalone DB fallback.
func (c *Client) SetFallbackDataDir(dir string) {
	if c == nil {
		return
	}
	c.fallbackDataDir = strings.TrimSpace(dir)
	c.localDB = nil
}

func (c *Client) ensureLocalDB() (*localKVStore, error) {
	if c.localDB != nil {
		return c.localDB, nil
	}
	dir := c.fallbackDataDir
	if dir == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
			id := c.appID
			if id == "" {
				id = "default"
			}
			dir = cfgDir + string(os.PathSeparator) + "ToolHub-Standalone" + string(os.PathSeparator) + id
		} else {
			dir = os.TempDir()
		}
	}
	c.localDB = newLocalKVStore(dir)
	return c.localDB, nil
}

// HostInfo describes the ToolHub host runtime, theme, and current logged-in user.
type HostInfo struct {
	APIVersion   string       `json:"api_version"`
	AppID        string       `json:"app_id"`
	HostVersion  string       `json:"host_version"`
	HubName      string       `json:"hub_name"`
	OS           string       `json:"os"`
	Arch         string       `json:"arch"`
	Theme        string       `json:"theme"`
	DesktopMode  bool         `json:"desktop_mode"`
	OfflineMode  bool         `json:"offline_mode"`
	GatewayURL   string       `json:"gateway_url,omitempty"`
	User         *UserProfile `json:"user,omitempty"`
	Capabilities []string     `json:"capabilities"`
	Hosted       bool         `json:"hosted"`
}

// UserProfile is the sanitized ToolHub user identity exposed to applets.
type UserProfile struct {
	Username     string   `json:"username"`
	DisplayName  string   `json:"display_name"`
	Organization string   `json:"organization"`
	AccountType  string   `json:"account_type"`
	Roles        []string `json:"roles"`
	IsAdmin      bool     `json:"is_admin"`
}

// Info queries ToolHub host metadata, theme, and user identity.
// In standalone mode it returns local runtime info with Hosted=false.
func (c *Client) Info(ctx context.Context) (*HostInfo, error) {
	if !c.Connected() {
		return localStandaloneInfo(c.appID, c.gatewayURL), nil
	}
	var out HostInfo
	if err := c.doJSON(ctx, http.MethodGet, "/api/host/v1/info", nil, &out); err != nil {
		return nil, err
	}
	out.Hosted = true
	return &out, nil
}

// User returns the currently logged-in ToolHub user profile (or nil if anonymous/standalone).
func (c *Client) User(ctx context.Context) (*UserProfile, error) {
	info, err := c.Info(ctx)
	if err != nil {
		return nil, err
	}
	return info.User, nil
}

// Notification configures a desktop system notification.
type Notification struct {
	ID       string `json:"id,omitempty"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Body     string `json:"body"`
	Silent   bool   `json:"silent,omitempty"`
}

// Notify displays a native desktop notification via ToolHub (or local mygo when standalone).
func (c *Client) Notify(ctx context.Context, n Notification) error {
	if !c.Connected() {
		return localNotify(n)
	}
	return c.doJSON(ctx, http.MethodPost, "/api/host/v1/notify", n, nil)
}

// Event is a realtime event pushed by ToolHub over SSE (/api/host/v1/events).
type Event struct {
	Type      string `json:"type"` // connected | theme_changed | user_changed | catalog_updated
	Timestamp string `json:"timestamp,omitempty"`
	Theme     string `json:"theme,omitempty"`
	Username  string `json:"username,omitempty"`
	LoggedIn  bool   `json:"logged_in,omitempty"`
	LastSync  string `json:"last_sync,omitempty"`
}

// Subscribe opens an SSE stream to receive realtime ToolHub host events (such as theme changes).
func (c *Client) Subscribe(ctx context.Context) (<-chan Event, context.CancelFunc, error) {
	if !c.Connected() {
		return nil, nil, ErrNotHosted
	}
	subCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(subCtx, http.MethodGet, c.baseURL+"/api/host/v1/events", nil)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header.Set(hostTokenHeader, c.token)
	req.Header.Set("Accept", "text/event-stream")

	streamClient := &http.Client{}
	resp, err := streamClient.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		cancel()
		return nil, nil, parseAPIError(resp.StatusCode, raw)
	}

	ch := make(chan Event, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" {
				continue
			}
			var evt Event
			if json.Unmarshal([]byte(payload), &evt) == nil && evt.Type != "" {
				select {
				case ch <- evt:
				case <-subCtx.Done():
					return
				}
			}
		}
	}()
	return ch, cancel, nil
}

// ClipboardAPI reads and writes the system clipboard.
type ClipboardAPI struct{ c *Client }

func (a *ClipboardAPI) ReadText(ctx context.Context) (string, error) {
	if !a.c.Connected() {
		return localClipboardReadText()
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := a.c.doJSON(ctx, http.MethodGet, "/api/host/v1/clipboard/text", nil, &out); err != nil {
		return "", err
	}
	return out.Text, nil
}

func (a *ClipboardAPI) WriteText(ctx context.Context, text string) error {
	if !a.c.Connected() {
		return localClipboardWriteText(text)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/clipboard/text", map[string]string{"text": text}, nil)
}

func (a *ClipboardAPI) ReadImage(ctx context.Context) ([]byte, error) {
	if !a.c.Connected() {
		return localClipboardReadImage()
	}
	var out struct {
		PNGBase64 string `json:"png_base64"`
		HasImage  bool   `json:"has_image"`
	}
	if err := a.c.doJSON(ctx, http.MethodGet, "/api/host/v1/clipboard/image", nil, &out); err != nil {
		return nil, err
	}
	if !out.HasImage || out.PNGBase64 == "" {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(out.PNGBase64)
}

func (a *ClipboardAPI) WriteImage(ctx context.Context, pngBytes []byte) error {
	if len(pngBytes) == 0 {
		return errors.New("pngBytes 不能为空")
	}
	if !a.c.Connected() {
		return localClipboardWriteImage(pngBytes)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/clipboard/image", map[string]string{
		"png_base64": base64.StdEncoding.EncodeToString(pngBytes),
	}, nil)
}

// KVDoc is a versioned key-value record stored in ToolHub's per-app isolated local database.
type KVDoc struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	Rev       int64           `json:"rev"`
	UpdatedAt string          `json:"updated_at"`
}

// Unmarshal decodes the document's JSON payload into dst.
func (d KVDoc) Unmarshal(dst any) error {
	return json.Unmarshal(d.Value, dst)
}

// DBAPI provides per-tool isolated persistent key-value storage (analogous to utools.db).
type DBAPI struct{ c *Client }

func (a *DBAPI) Put(ctx context.Context, key string, value any) (KVDoc, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return KVDoc{}, err
	}
	return a.PutRaw(ctx, key, raw)
}

func (a *DBAPI) PutRaw(ctx context.Context, key string, rawJSON json.RawMessage) (KVDoc, error) {
	if !a.c.Connected() {
		db, err := a.c.ensureLocalDB()
		if err != nil {
			return KVDoc{}, err
		}
		return db.Put(key, rawJSON)
	}
	var out struct {
		Doc KVDoc `json:"doc"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/db/put", map[string]any{
		"key":   key,
		"value": rawJSON,
	}, &out); err != nil {
		return KVDoc{}, err
	}
	return out.Doc, nil
}

func (a *DBAPI) GetDoc(ctx context.Context, key string) (KVDoc, bool, error) {
	if !a.c.Connected() {
		db, err := a.c.ensureLocalDB()
		if err != nil {
			return KVDoc{}, false, err
		}
		return db.Get(key)
	}
	var out struct {
		Found bool  `json:"found"`
		Doc   KVDoc `json:"doc"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/db/get", map[string]string{"key": key}, &out); err != nil {
		return KVDoc{}, false, err
	}
	return out.Doc, out.Found, nil
}

// Get fetches the record for key and decodes it into dst. Returns (false, nil) if not found.
func (a *DBAPI) Get(ctx context.Context, key string, dst any) (bool, error) {
	doc, found, err := a.GetDoc(ctx, key)
	if err != nil || !found {
		return false, err
	}
	if dst != nil {
		if err := json.Unmarshal(doc.Value, dst); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (a *DBAPI) Delete(ctx context.Context, key string) (bool, error) {
	if !a.c.Connected() {
		db, err := a.c.ensureLocalDB()
		if err != nil {
			return false, err
		}
		return db.Delete(key)
	}
	var out struct {
		Deleted bool `json:"deleted"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/db/delete", map[string]string{"key": key}, &out); err != nil {
		return false, err
	}
	return out.Deleted, nil
}

func (a *DBAPI) List(ctx context.Context, prefix string) ([]KVDoc, error) {
	if !a.c.Connected() {
		db, err := a.c.ensureLocalDB()
		if err != nil {
			return nil, err
		}
		return db.List(prefix), nil
	}
	var out struct {
		Docs []KVDoc `json:"docs"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/db/list", map[string]string{"prefix": prefix}, &out); err != nil {
		return nil, err
	}
	return out.Docs, nil
}

// FileFilter limits file extensions in open/save dialogs.
type FileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

type OpenDialogOptions struct {
	Title       string       `json:"title,omitempty"`
	DefaultPath string       `json:"default_path,omitempty"`
	ButtonLabel string       `json:"button_label,omitempty"`
	Directory   bool         `json:"directory,omitempty"`
	Multiple    bool         `json:"multiple,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

type SaveDialogOptions struct {
	Title       string       `json:"title,omitempty"`
	DefaultPath string       `json:"default_path,omitempty"`
	ButtonLabel string       `json:"button_label,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

type MessageDialogOptions struct {
	Type    string   `json:"type,omitempty"` // info | warning | error | question | none
	Title   string   `json:"title,omitempty"`
	Message string   `json:"message"`
	Detail  string   `json:"detail,omitempty"`
	Buttons []string `json:"buttons,omitempty"`
}

// DialogAPI invokes native OS file pickers and message dialogs.
type DialogAPI struct{ c *Client }

func (a *DialogAPI) Open(ctx context.Context, opts OpenDialogOptions) ([]string, error) {
	if !a.c.Connected() {
		return localDialogOpen(opts)
	}
	var out struct {
		Paths []string `json:"paths"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/dialog/open", opts, &out); err != nil {
		return nil, err
	}
	return out.Paths, nil
}

func (a *DialogAPI) Save(ctx context.Context, opts SaveDialogOptions) (string, error) {
	if !a.c.Connected() {
		return localDialogSave(opts)
	}
	var out struct {
		Path string `json:"path"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/dialog/save", opts, &out); err != nil {
		return "", err
	}
	return out.Path, nil
}

func (a *DialogAPI) Message(ctx context.Context, opts MessageDialogOptions) (int, error) {
	if !a.c.Connected() {
		return localDialogMessage(opts)
	}
	var out struct {
		Button int `json:"button"`
	}
	if err := a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/dialog/message", opts, &out); err != nil {
		return -1, err
	}
	return out.Button, nil
}

// ShellAPI opens URLs, files, folders, or moves files safely to system trash.
type ShellAPI struct{ c *Client }

func validateExternalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("url 不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "", errors.New("无效的 URL 格式")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return raw, nil
	default:
		return "", fmt.Errorf("安全策略仅允许打开 http/https/mailto 链接，拒绝 %s://", u.Scheme)
	}
}

func (a *ShellAPI) OpenURL(ctx context.Context, rawURL string) error {
	safeURL, err := validateExternalURL(rawURL)
	if err != nil {
		return err
	}
	if !a.c.Connected() {
		return localShellOpenExternal(safeURL)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/shell/open-url", map[string]string{"url": safeURL}, nil)
}

func (a *ShellAPI) OpenPath(ctx context.Context, path string) error {
	if !a.c.Connected() {
		return localShellOpenPath(path)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/shell/open-path", map[string]string{"path": path}, nil)
}

func (a *ShellAPI) ShowInFolder(ctx context.Context, path string) error {
	if !a.c.Connected() {
		return localShellShowInFolder(path)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/shell/show-in-folder", map[string]string{"path": path}, nil)
}

func (a *ShellAPI) Trash(ctx context.Context, path string) error {
	if !a.c.Connected() {
		return localShellTrash(path)
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/shell/trash", map[string]string{"path": path}, nil)
}

// WindowAPI controls the ToolHub host workbench and quick launcher window.
type WindowAPI struct{ c *Client }

func (a *WindowAPI) ShowHost(ctx context.Context) error {
	if !a.c.Connected() {
		return ErrNotHosted
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/window/show", nil, nil)
}

func (a *WindowAPI) HideHost(ctx context.Context) error {
	if !a.c.Connected() {
		return ErrNotHosted
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/window/hide", nil, nil)
}

func (a *WindowAPI) ToggleQuick(ctx context.Context) error {
	if !a.c.Connected() {
		return ErrNotHosted
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/window/toggle-quick", nil, nil)
}

// AppBrief is a summary of another authorized tool available in ToolHub.
type AppBrief struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	Version      string `json:"version"`
	Summary      string `json:"summary,omitempty"`
	PackageType  string `json:"package_type,omitempty"`
	Installed    bool   `json:"installed"`
	RunningCount int    `json:"running_count"`
}

// AppsAPI enables cross-tool discovery and launching within the user's RBAC permissions.
type AppsAPI struct{ c *Client }

func (a *AppsAPI) List(ctx context.Context) ([]AppBrief, error) {
	if !a.c.Connected() {
		return nil, ErrNotHosted
	}
	var out struct {
		Apps []AppBrief `json:"apps"`
	}
	if err := a.c.doJSON(ctx, http.MethodGet, "/api/host/v1/apps", nil, &out); err != nil {
		return nil, err
	}
	return out.Apps, nil
}

func (a *AppsAPI) Open(ctx context.Context, toolID string, forceNew bool) error {
	if !a.c.Connected() {
		return ErrNotHosted
	}
	return a.c.doJSON(ctx, http.MethodPost, "/api/host/v1/apps/open", map[string]any{
		"id":        strings.TrimSpace(toolID),
		"force_new": forceNew,
	}, nil)
}

// SSOExchangeOptions configures exchanging ToolHub's local SSO ticket for a scoped cloud token.
type SSOExchangeOptions struct {
	DeviceID   string `json:"device_id,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	OSArch     string `json:"os_arch,omitempty"`
}

// SSOResult holds the derived scoped cloud token (thapp_...) returned by ToolHub SSO.
type SSOResult struct {
	Token       string       `json:"token"`
	AppID       string       `json:"app_id"`
	Scopes      []string     `json:"scopes"`
	ExpiresAt   string       `json:"expires_at"`
	GatewayURL  string       `json:"gateway_url"`
	DeviceID    string       `json:"device_id,omitempty"`
	User        *UserProfile `json:"user,omitempty"`
}

// SSOAPI exchanges the process-bound host SSO ticket for a scoped cloud token.
type SSOAPI struct{ c *Client }

func (a *SSOAPI) Available() bool {
	return a.c != nil && a.c.baseURL != "" && a.c.ssoTicket != ""
}

func (a *SSOAPI) Exchange(ctx context.Context, opts SSOExchangeOptions) (*SSOResult, error) {
	if !a.Available() {
		return nil, errors.New("当前进程未注入 ToolHub SSO 票据（需在工具配置中声明 auth_scopes 并由 ToolHub 启动）")
	}
	var body io.Reader
	b, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}
	body = bytes.NewReader(b)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.c.baseURL+"/api/host/sso/exchange", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set(ssoTicketHeader, a.c.ssoTicket)
	resp, err := a.c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, parseAPIError(resp.StatusCode, raw)
	}
	var out SSOResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.GatewayURL == "" {
		out.GatewayURL = a.c.gatewayURL
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var rdr io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	req.Header.Set(hostTokenHeader, c.token)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return parseAPIError(resp.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func parseAPIError(status int, raw []byte) error {
	var ep struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &ep) == nil && strings.TrimSpace(ep.Error) != "" {
		return errors.New(ep.Error)
	}
	return fmt.Errorf("ToolHub Host API 返回 HTTP %d", status)
}
