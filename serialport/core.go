package serialport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aq99198/ToolHub-sdk/internal/coreclient"
	"go.bug.st/serial"
)

var backend struct {
	sync.Mutex
	client *coreclient.Client
	stop   func()
}

// RequireCore verifies the endpoint or starts the bundled Core before a hardware-dependent app is shown.
func RequireCore() error {
	_, err := currentCore(true)
	return err
}

// CloseCore releases a bundled process. A runtime provided by the parent remains owned by the parent.
func CloseCore() {
	backend.Lock()
	defer backend.Unlock()
	if backend.client != nil {
		backend.client.Close()
		backend.client = nil
	}
	if backend.stop != nil {
		backend.stop()
		backend.stop = nil
	}
}

func currentCore(required bool) (*coreclient.Client, error) {
	backend.Lock()
	defer backend.Unlock()
	if backend.client != nil {
		return backend.client, nil
	}
	ep := coreclient.FromEnv()
	var stop func()
	if ep == (coreclient.Endpoint{}) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		name := "toolhub-core"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		// A Core built against this SDK owns the native ports itself.
		if filepath.Base(exe) == name {
			return nil, nil
		}
		path := filepath.Join(filepath.Dir(exe), name)
		if envPath := os.Getenv("TOOLHUB_CORE_PATH"); envPath != "" {
			if _, statErr := os.Stat(envPath); statErr == nil {
				path = envPath
			}
		}
		if _, err = os.Stat(path); err != nil {
			if !required && errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, fmt.Errorf("请完整解包 ToolHub Core: %w", err)
		}
		ep, stop, err = coreclient.Start(path)
		if err != nil {
			return nil, err
		}
	}
	c, err := coreclient.Connect(ep)
	if err != nil {
		if stop != nil {
			stop()
		}
		return nil, err
	}
	backend.client, backend.stop = c, stop
	return c, nil
}

const coreChunk = 256 * 1024
const corePoll = 40 * time.Millisecond

type corePort struct {
	client  *coreclient.Client
	path    string
	timeout atomic.Int64
}

func openCorePort(c *coreclient.Client, name string, mode *Mode) (Port, error) {
	bits := mode.InitialStatusBits
	if bits == nil {
		bits = &ModemOutputBits{DTR: true, RTS: true}
	}
	baud, dataBits := mode.BaudRate, mode.DataBits
	if baud == 0 {
		baud = 9600
	}
	if dataBits == 0 {
		dataBits = 8
	}
	var res struct {
		ID string `json:"session_id"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	err := c.Call(ctx, http.MethodPost, "serial/sessions", map[string]any{
		"port": name, "baud_rate": baud, "data_bits": dataBits, "parity": mode.Parity, "stop_bits": mode.StopBits,
		"dtr": bits.DTR, "rts": bits.RTS, "read_timeout_ms": corePoll.Milliseconds(),
	}, &res)
	if err != nil {
		return nil, err
	}
	if res.ID == "" {
		return nil, errors.New("Core 未返回串口会话")
	}
	p := &corePort{client: c, path: "serial/sessions/" + url.PathEscape(res.ID)}
	p.timeout.Store(int64(serial.NoTimeout))
	return p, nil
}

type portResult struct {
	Data    []byte `json:"data"`
	Written int    `json:"written"`
	Error   string `json:"error"`
}

func (p *corePort) request(ctx context.Context, method, suffix string, in any) (portResult, error) {
	var res portResult
	err := p.client.Call(ctx, method, p.path+suffix, in, &res)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	return res, err
}

func (p *corePort) Read(buf []byte) (int, error) { return p.ReadContext(context.Background(), buf) }
func (p *corePort) ReadContext(ctx context.Context, buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	timeout := time.Duration(p.timeout.Load())
	deadline := time.Now().Add(timeout)
	for {
		wait := corePoll
		if timeout >= 0 {
			wait = min(wait, max(0, time.Until(deadline)))
		}
		req := map[string]int{"size": min(len(buf), coreChunk)}
		if p.client.SerialRevision >= 2 {
			req["timeout_ms"] = int((wait + time.Millisecond - 1) / time.Millisecond)
		}
		pollCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		res, err := p.request(pollCtx, http.MethodPost, "/read", req)
		cancel()
		if len(res.Data) > req["size"] {
			return 0, errors.New("Core 返回的字节数超过读取长度")
		}
		if len(res.Data) > 0 || err != nil {
			return copy(buf, res.Data), err
		}
		if timeout >= 0 && !time.Now().Before(deadline) {
			return 0, nil
		}
	}
}
func (p *corePort) Write(buf []byte) (int, error) { return p.WriteContext(context.Background(), buf) }
func (p *corePort) WriteContext(ctx context.Context, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		chunk := buf[total : total+min(len(buf)-total, coreChunk)]
		writeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		res, err := p.request(writeCtx, http.MethodPost, "/write", map[string][]byte{"data": chunk})
		cancel()
		if res.Written < 0 || res.Written > len(chunk) {
			return total, errors.New("Core 返回的写入字节数无效")
		}
		total += res.Written
		if err != nil {
			return total, err
		}
		if res.Written != len(chunk) {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}
func (p *corePort) SetReadTimeout(d time.Duration) error {
	if d < 0 && d != serial.NoTimeout {
		return errors.New("无效的串口读取超时")
	}
	p.timeout.Store(int64(d))
	return nil
}

func (p *corePort) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_, err := p.request(ctx, http.MethodDelete, "", nil)
	return err
}
func (p *corePort) ResetInputBuffer() error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_, err := p.request(ctx, http.MethodPost, "/discard-input", nil)
	return err
}

type controlRequest struct {
	Op       string        `json:"op"`
	On       bool          `json:"on,omitempty"`
	Mode     *Mode         `json:"mode,omitempty"`
	Duration time.Duration `json:"duration_ns,omitempty"`
}

func (p *corePort) control(r controlRequest) error {
	if p.client.SerialRevision < 2 {
		return errors.New("该串口操作需要 Core 1.1.0 或更新版本")
	}
	_, err := p.request(context.Background(), http.MethodPost, "/control", r)
	return err
}
func (p *corePort) SetMode(m *Mode) error    { return p.control(controlRequest{Op: "mode", Mode: m}) }
func (p *corePort) SetDTR(on bool) error     { return p.control(controlRequest{Op: "dtr", On: on}) }
func (p *corePort) SetRTS(on bool) error     { return p.control(controlRequest{Op: "rts", On: on}) }
func (p *corePort) ResetOutputBuffer() error { return p.control(controlRequest{Op: "discard-output"}) }
func (p *corePort) Drain() error             { return p.control(controlRequest{Op: "drain"}) }
func (p *corePort) Break(d time.Duration) error {
	return p.control(controlRequest{Op: "break", Duration: d})
}
func (p *corePort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	if p.client.SerialRevision < 2 {
		return nil, errors.New("读取调制解调器状态需要 Core 1.1.0 或更新版本")
	}
	var bits serial.ModemStatusBits
	err := p.client.Call(context.Background(), http.MethodPost, p.path+"/control", controlRequest{Op: "status"}, &bits)
	if err != nil {
		return nil, err
	}
	return &bits, nil
}
