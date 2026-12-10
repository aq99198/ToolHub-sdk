package coreclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"time"
)

type Endpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func FromEnv() Endpoint {
	return Endpoint{os.Getenv("TOOLHUB_CORE_URL"), os.Getenv("TOOLHUB_CORE_TOKEN")}
}

type Client struct {
	baseURL        string
	token          string
	http           *http.Client
	SerialRevision int
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

func Start(path string) (Endpoint, func(), error) {
	cmd := exec.Command(path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Endpoint{}, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return Endpoint{}, nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return Endpoint{}, nil, fmt.Errorf("启动 ToolHub Core: %w", err)
	}
	var endpoint Endpoint
	ready := make(chan error, 1)
	go func() {
		ready <- json.NewDecoder(io.LimitReader(stdout, 4096)).Decode(&endpoint)
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err = <-ready:
	case <-timer.C:
		err = errors.New("等待本地地址超时")
	}
	_ = stdout.Close()
	if err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return Endpoint{}, nil, fmt.Errorf("ToolHub Core 未就绪: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return endpoint, func() {
		_ = stdin.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}, nil
}

func Connect(endpoint Endpoint) (*Client, error) {
	u, err := url.Parse(endpoint.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || endpoint.Token == "" {
		return nil, errors.New("ToolHub Core 本地地址或会话令牌无效")
	}
	c := &Client{
		baseURL: "http://" + u.Host, token: endpoint.Token,
		http: &http.Client{
			Transport: &http.Transport{MaxIdleConnsPerHost: 16},

			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	var health struct {
		APIVersion     int `json:"api_version"`
		SerialRevision int `json:"serial_revision"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Call(ctx, http.MethodGet, "health", nil, &health); err != nil {
		c.http.CloseIdleConnections()
		return nil, err
	}
	if health.APIVersion != 1 {
		c.http.CloseIdleConnections()
		return nil, fmt.Errorf("不兼容的 ToolHub Core 接口版本 %d", health.APIVersion)
	}
	c.SerialRevision = health.SerialRevision
	return c, nil
}

func (c *Client) Call(ctx context.Context, method, path string, value, out any) error {
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/core/v1/"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("调用 ToolHub Core: %w", err)
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var res struct {
			Error string `json:"error"`
		}
		if decoder.Decode(&res) == nil && res.Error != "" {
			return fmt.Errorf("ToolHub Core: %s", res.Error)
		}
		return fmt.Errorf("ToolHub Core 返回 HTTP %d", resp.StatusCode)
	}
	return decoder.Decode(out)
}
