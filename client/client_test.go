package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClientThreeStepPublish(t *testing.T) {
	var uploadedBytes []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer thdev_test123" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/dev/publish/prepare":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(PrepareResponse{
				OK:                 true,
				SubmissionID:       "sub_mock_1",
				AutoApprovePublish: true,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/dev/publish/upload/sub_mock_1":
			b, _ := io.ReadAll(r.Body)
			uploadedBytes = b
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "uploaded_bytes": len(b)})
		case r.Method == http.MethodPost && r.URL.Path == "/api/dev/publish/commit/sub_mock_1":
			_ = json.NewEncoder(w).Encode(CommitResponse{
				OK:           true,
				Status:       "approved",
				AutoApproved: true,
				SubmissionID: "sub_mock_1",
				Message:      "ok",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmpFile := filepath.Join(t.TempDir(), "demo-1.0.0.exe.gz")
	payload := []byte("HELLO_STREAM_PAYLOAD")
	if err := os.WriteFile(tmpFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	cli := New(srv.URL, "thdev_test123")
	var lastSent int64
	res, err := cli.Publish(context.Background(), PrepareRequest{
		ID:               "demo-tool",
		Name:             "Demo",
		Version:          "1.0.0",
		OriginalFilename: "demo-1.0.0.exe.gz",
		Compressed:       "gzip",
		RawSHA256:        "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}, tmpFile, func(sent, _ int64) {
		lastSent = sent
	})
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if !res.AutoApproved || res.Status != "approved" {
		t.Fatalf("unexpected commit resp: %+v", res)
	}
	if string(uploadedBytes) != string(payload) || lastSent != int64(len(payload)) {
		t.Fatalf("stream mismatch: got %q sent=%d", string(uploadedBytes), lastSent)
	}
}
