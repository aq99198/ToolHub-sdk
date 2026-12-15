package hostapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudSyncAPI_HostProxyRoundTrip(t *testing.T) {
	ctx := context.Background()
	docs := map[string]CloudSyncDoc{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(hostTokenHeader) != "tok-123" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/host/v1/cloudsync/status" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(CloudSyncStatus{
				Available:  true,
				AppID:      "demo-app",
				GatewayURL: "https://tools.example.com",
				LoggedIn:   true,
				User:       "张工",
			})
		case r.URL.Path == "/api/host/v1/cloudsync/recipes" && r.Method == http.MethodGet:
			items := make([]CloudSyncEntry, 0, len(docs))
			for _, d := range docs {
				items = append(items, d.Entry)
			}
			_ = json.NewEncoder(w).Encode(CloudSyncListResult{Items: items, CanWrite: true, Actor: "张工"})
		case r.URL.Path == "/api/host/v1/cloudsync/recipes/r1" && r.Method == http.MethodPut:
			var req CloudSyncPutRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			raw, _ := json.Marshal(req.Content)
			req.Entry.ID = "r1"
			docs["r1"] = CloudSyncDoc{Entry: req.Entry, Content: raw}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "entry": req.Entry})
		case r.URL.Path == "/api/host/v1/cloudsync/recipes/r1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(docs["r1"])
		case r.URL.Path == "/api/host/v1/cloudsync/recipes/r1" && r.Method == http.MethodDelete:
			delete(docs, "r1")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "tok-123", WithAppID("demo-app"))
	st, err := cli.CloudSync.Status(ctx)
	if err != nil || !st.Available || st.User != "张工" {
		t.Fatalf("unexpected status: %+v err=%v", st, err)
	}
	entry, err := cli.CloudSync.Put(ctx, "recipes", "r1", CloudSyncPutRequest{
		Entry:   CloudSyncEntry{Name: "测试配方", Version: "1.0.1", Hash: "abc123"},
		Content: map[string]any{"steps": 3},
	})
	if err != nil || entry.Version != "1.0.1" {
		t.Fatalf("Put failed: %+v err=%v", entry, err)
	}
	list, err := cli.CloudSync.List(ctx, "recipes")
	if err != nil || len(list.Items) != 1 || !list.CanWrite {
		t.Fatalf("List failed: %+v err=%v", list, err)
	}
	doc, err := cli.CloudSync.Get(ctx, "recipes", "r1")
	if err != nil || doc.Entry.ID != "r1" || string(doc.Content) != `{"steps":3}` {
		t.Fatalf("Get failed: %+v err=%v", doc, err)
	}
	if err := cli.CloudSync.Delete(ctx, "recipes", "r1"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
}
