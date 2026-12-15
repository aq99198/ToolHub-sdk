package hostapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStandaloneFallbackDBAndSecurity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := New("", "", WithAppID("demo-tool"), WithFallbackDataDir(dir))
	if c.Connected() {
		t.Fatal("expected Connected() == false in standalone mode")
	}

	info, err := c.Info(ctx)
	if err != nil {
		t.Fatalf("Info failed: %v", err)
	}
	if info.Hosted || info.AppID != "demo-tool" {
		t.Fatalf("unexpected standalone info: %+v", info)
	}

	// Put, Get, List, Delete with persistence across client instances
	type portCfg struct {
		Port string `json:"port"`
		Baud int    `json:"baud"`
	}
	doc, err := c.DB.Put(ctx, "uart:default", portCfg{Port: "COM5", Baud: 921600})
	if err != nil || doc.Rev != 1 {
		t.Fatalf("Put failed: doc=%+v err=%v", doc, err)
	}
	_, err = c.DB.Put(ctx, "uart:backup", portCfg{Port: "COM6", Baud: 115200})
	if err != nil {
		t.Fatalf("Put backup failed: %v", err)
	}
	_, err = c.DB.Put(ctx, "other:key", "hello")
	if err != nil {
		t.Fatalf("Put other failed: %v", err)
	}

	// Re-open with a fresh client pointing to the same dir to verify disk persistence
	c2 := New("", "", WithAppID("demo-tool"), WithFallbackDataDir(dir))
	var got portCfg
	found, err := c2.DB.Get(ctx, "uart:default", &got)
	if err != nil || !found || got.Port != "COM5" || got.Baud != 921600 {
		t.Fatalf("Get mismatch: found=%v got=%+v err=%v", found, got, err)
	}

	list, err := c2.DB.List(ctx, "uart:")
	if err != nil || len(list) != 2 {
		t.Fatalf("List prefix mismatch: len=%d err=%v", len(list), err)
	}

	deleted, err := c2.DB.Delete(ctx, "uart:backup")
	if err != nil || !deleted {
		t.Fatalf("Delete failed: deleted=%v err=%v", deleted, err)
	}

	// Host-only APIs return ErrNotHosted in standalone mode
	if _, err := c2.Apps.List(ctx); err != ErrNotHosted {
		t.Fatalf("expected ErrNotHosted for Apps.List, got %v", err)
	}
	if err := c2.Window.ShowHost(ctx); err != ErrNotHosted {
		t.Fatalf("expected ErrNotHosted for Window.ShowHost, got %v", err)
	}
	if err := c2.Shell.OpenURL(ctx, "file:///etc/passwd"); err == nil {
		t.Fatal("expected error for file:// scheme")
	}
}

func TestHostedClientRoundTripAndSSE(t *testing.T) {
	const wantToken = "thhost_test_token_123"
	var clipText string

	mux := http.NewServeMux()
	checkTok := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get(hostTokenHeader) != wantToken {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/host/v1/info", func(w http.ResponseWriter, r *http.Request) {
		if !checkTok(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"api_version":  "v1",
			"app_id":       "uart-tool",
			"host_version": "0.6.17",
			"theme":        "dark",
			"user": map[string]any{
				"username":     "alice@satellai.com",
				"display_name": "Alice",
				"roles":        []string{"研发全员"},
			},
		})
	})
	mux.HandleFunc("/api/host/v1/clipboard/text", func(w http.ResponseWriter, r *http.Request) {
		if !checkTok(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			var req struct{ Text string `json:"text"` }
			_ = json.NewDecoder(r.Body).Decode(&req)
			clipText = req.Text
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": clipText})
	})
	mux.HandleFunc("/api/host/v1/apps", func(w http.ResponseWriter, r *http.Request) {
		if !checkTok(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"apps": []map[string]any{{"id": "ble-tool", "name": "蓝牙工具", "installed": true}},
		})
	})
	mux.HandleFunc("/api/host/v1/events", func(w http.ResponseWriter, r *http.Request) {
		if !checkTok(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"type\":\"theme_changed\",\"theme\":\"dark\"}\n\n")
		flusher.Flush()
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c := New(srv.URL, wantToken, WithAppID("uart-tool"))
	if !c.Connected() {
		t.Fatal("expected Connected() == true")
	}

	user, err := c.User(ctx)
	if err != nil || user == nil || user.Username != "alice@satellai.com" {
		t.Fatalf("User mismatch: user=%+v err=%v", user, err)
	}
	if err := c.Clipboard.WriteText(ctx, "hello-host"); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}
	gotText, err := c.Clipboard.ReadText(ctx)
	if err != nil || gotText != "hello-host" {
		t.Fatalf("ReadText mismatch: %q err=%v", gotText, err)
	}
	apps, err := c.Apps.List(ctx)
	if err != nil || len(apps) != 1 || apps[0].ID != "ble-tool" {
		t.Fatalf("Apps.List mismatch: %+v err=%v", apps, err)
	}

	evCh, stop, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer stop()
	select {
	case ev := <-evCh:
		if ev.Type != "theme_changed" || ev.Theme != "dark" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for SSE event")
	}
}
