package serialport

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOldSerialCallsUseCore(t *testing.T) {
	var sent bytes.Buffer
	calls := make(chan string, 20)
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing session credential")
		}
		res := any(map[string]any{})
		path := strings.TrimPrefix(r.URL.Path, "/api/core/v1/")
		switch path {
		case "health":
			res = map[string]int{"api_version": 1, "serial_revision": 2}
		case "serial/ports":
			res = []PortDetails{{Name: "CORE"}}
		case "serial/sessions":
			var opts struct {
				DTR, RTS bool
				DataBits int `json:"data_bits"`
			}
			json.NewDecoder(r.Body).Decode(&opts)
			if !opts.DTR || !opts.RTS || opts.DataBits != 8 {
				t.Error("changed port defaults")
			}
			res = map[string]string{"session_id": "s"}
		case "serial/sessions/s/write":
			var req portResult
			json.NewDecoder(r.Body).Decode(&req)
			calls <- "write"
			n, _ := sent.Write(req.Data)
			res = portResult{Written: n}
		case "serial/sessions/s/read":
			var req struct {
				Size    int
				Timeout int `json:"timeout_ms"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Timeout != 0 {
				t.Error("polling read blocked")
			}
			res = portResult{Data: sent.Next(req.Size)}
		case "serial/sessions/s/control":
			var req controlRequest
			json.NewDecoder(r.Body).Decode(&req)
			calls <- req.Op
			if req.Op == "status" {
				res = map[string]bool{"CTS": true}
			}
		case "serial/sessions/s/discard-input":
			calls <- "discard-input"
		case "serial/sessions/s":
			if r.Method != "DELETE" {
				t.Error("missing delete")
			}
		default:
			t.Error(path)
		}
		json.NewEncoder(w).Encode(res)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("TOOLHUB_CORE_URL", srv.URL)
	t.Setenv("TOOLHUB_CORE_TOKEN", "test")
	defer CloseCore()
	ports, err := List()
	if err != nil || len(ports) != 1 || ports[0].Name != "CORE" {
		t.Fatalf("List: %v %v", ports, err)
	}
	p, err := Open("COM7", &Mode{BaudRate: 115200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	data := bytes.Repeat([]byte{0, 255}, coreChunk/2+1)
	n, err := p.Write(data)
	if n != len(data) || err != nil {
		t.Fatalf("Write %d %v", n, err)
	}
	if err = p.SetReadTimeout(0); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(data))
	if _, err = io.ReadFull(p, buf); err != nil || !bytes.Equal(data, buf) {
		t.Fatal("changed raw bytes", err)
	}
	for _, err := range []error{p.SetMode(&Mode{BaudRate: 9600}), p.SetDTR(false), p.SetRTS(true), p.Drain(), p.ResetInputBuffer(), p.ResetOutputBuffer(), p.Break(time.Millisecond)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	bits, err := p.GetModemStatusBits()
	if err != nil || !bits.CTS {
		t.Fatal(bits, err)
	}
	for _, want := range []string{"write", "write", "mode", "dtr", "rts", "drain", "discard-input", "discard-output", "break", "status"} {
		select {
		case got := <-calls:
			if got != want {
				t.Fatalf("want %s, got %s", want, got)
			}
		default:
			t.Fatal("missing", want)
		}
	}
}
