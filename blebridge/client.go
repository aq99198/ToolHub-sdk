package blebridge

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

// Client is a pure-Go, zero-CGO HTTP/SSE client talking to ToolHub's local BLE hardware bridge.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

type ScanDevice struct {
	Address          string            `json:"address"`
	Name             string            `json:"name"`
	RSSI             int16             `json:"rssi"`
	ServiceUUIDs     []string          `json:"service_uuids,omitempty"`
	ManufacturerData map[string]string `json:"manufacturer_data,omitempty"`
}

// ScanDeviceWithServiceData is returned only by ScanWithServiceData.
type ScanDeviceWithServiceData struct {
	ScanDevice
	// ServiceData maps lowercase, full service UUIDs to the advertised payload
	// without the UUID. An empty map means no data, nil means an older bridge.
	ServiceData map[string][]byte `json:"service_data"`
}

type ConnectResult struct {
	SessionID string `json:"session_id"`
	Address   string `json:"address"`
	Name      string `json:"name"`
}

type DiscoveredService struct {
	UUID            string   `json:"uuid"`
	Characteristics []string `json:"characteristics"`
}

type Event struct {
	Type               string `json:"type"` // "notify" | "disconnected"
	Address            string `json:"address,omitempty"`
	ServiceUUID        string `json:"service_uuid,omitempty"`
	CharacteristicUUID string `json:"characteristic_uuid,omitempty"`
	DataBase64         string `json:"data_base64,omitempty"`
}

func (e Event) Data() []byte {
	if e.DataBase64 == "" {
		return nil
	}
	b, _ := base64.StdEncoding.DecodeString(e.DataBase64)
	return b
}

// FromEnv constructs a Client from TOOLHUB_BLE_BRIDGE & TOOLHUB_BLE_TOKEN injected by ToolHub.
func FromEnv() (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("TOOLHUB_BLE_BRIDGE")), "/")
	tok := strings.TrimSpace(os.Getenv("TOOLHUB_BLE_TOKEN"))
	if base == "" || tok == "" {
		return nil, errors.New("未检测到 ToolHub 蓝牙桥接环境，请通过 macOS 版 ToolHub 主程序启动本工具")
	}
	return &Client{
		BaseURL: base,
		Token:   tok,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (c *Client) doJSON(ctx context.Context, path string, reqBody any, out any) error {
	b, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-ToolHub-BLE-Token", c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var ep struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &ep)
		if ep.Error != "" {
			return errors.New(ep.Error)
		}
		return fmt.Errorf("ToolHub 蓝牙桥接返回 HTTP %d", resp.StatusCode)
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *Client) Scan(ctx context.Context, duration time.Duration) ([]ScanDevice, error) {
	if duration <= 0 {
		duration = 4 * time.Second
	}
	var resp struct {
		Devices []ScanDevice `json:"devices"`
	}
	if err := c.doJSON(ctx, "/api/ble-bridge/scan", map[string]any{
		"duration_ms": int(duration / time.Millisecond),
	}, &resp); err != nil {
		return nil, err
	}
	return resp.Devices, nil
}

// ScanWithServiceData requests the optional payloads. Legacy bridges ignore
// the request field and leave ServiceData nil.
func (c *Client) ScanWithServiceData(ctx context.Context, duration time.Duration) ([]ScanDeviceWithServiceData, error) {
	if duration <= 0 {
		duration = 4 * time.Second
	}
	var resp struct {
		Devices []ScanDeviceWithServiceData `json:"devices"`
	}
	if err := c.doJSON(ctx, "/api/ble-bridge/scan", map[string]any{
		"duration_ms":          int(duration / time.Millisecond),
		"include_service_data": true,
	}, &resp); err != nil {
		return nil, err
	}
	return resp.Devices, nil
}

func (c *Client) Connect(ctx context.Context, address string) (*ConnectResult, error) {
	var resp ConnectResult
	if err := c.doJSON(ctx, "/api/ble-bridge/connect", map[string]any{"address": address}, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) Disconnect(sessionID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.doJSON(ctx, "/api/ble-bridge/disconnect", map[string]any{"session_id": sessionID}, nil)
}

func (c *Client) Discover(ctx context.Context, sessionID string, serviceUUIDs []string) ([]DiscoveredService, error) {
	var resp struct {
		Services []DiscoveredService `json:"services"`
	}
	if err := c.doJSON(ctx, "/api/ble-bridge/discover", map[string]any{
		"session_id":    sessionID,
		"service_uuids": serviceUUIDs,
	}, &resp); err != nil {
		return nil, err
	}
	return resp.Services, nil
}

func (c *Client) Subscribe(ctx context.Context, sessionID, serviceUUID, charUUID string) error {
	return c.doJSON(ctx, "/api/ble-bridge/subscribe", map[string]any{
		"session_id":          sessionID,
		"service_uuid":        serviceUUID,
		"characteristic_uuid": charUUID,
	}, nil)
}

func (c *Client) Read(ctx context.Context, sessionID, serviceUUID, charUUID string, maxBytes int) ([]byte, error) {
	var resp struct {
		DataBase64 string `json:"data_base64"`
	}
	if err := c.doJSON(ctx, "/api/ble-bridge/read", map[string]any{
		"session_id":          sessionID,
		"service_uuid":        serviceUUID,
		"characteristic_uuid": charUUID,
		"max_bytes":           maxBytes,
	}, &resp); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(resp.DataBase64)
}

func (c *Client) Write(ctx context.Context, sessionID, serviceUUID, charUUID string, data []byte, withoutResponse bool) (int, error) {
	var resp struct {
		Written int `json:"written"`
	}
	if err := c.doJSON(ctx, "/api/ble-bridge/write", map[string]any{
		"session_id":          sessionID,
		"service_uuid":        serviceUUID,
		"characteristic_uuid": charUUID,
		"data_base64":         base64.StdEncoding.EncodeToString(data),
		"without_response":    withoutResponse,
	}, &resp); err != nil {
		return 0, err
	}
	return resp.Written, nil
}

// WatchEvents connects to the SSE event stream until ctx is cancelled or the stream ends.
func (c *Client) WatchEvents(ctx context.Context, sessionID string, onEvent func(Event)) error {
	u := fmt.Sprintf("%s/api/ble-bridge/events?session_id=%s&token=%s",
		c.BaseURL, url.QueryEscape(sessionID), url.QueryEscape(c.Token))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	streamClient := &http.Client{}
	resp, err := streamClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("订阅蓝牙事件流失败: HTTP %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(payload), &ev); err == nil && onEvent != nil {
			onEvent(ev)
		}
	}
	return sc.Err()
}
