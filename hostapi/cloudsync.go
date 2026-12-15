package hostapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// CloudSyncStatus describes whether ToolHub's platform cloud config sync is ready.
type CloudSyncStatus struct {
	Available  bool   `json:"available"`
	AppID      string `json:"app_id,omitempty"`
	GatewayURL string `json:"gateway_url,omitempty"`
	LoggedIn   bool   `json:"logged_in"`
	User       string `json:"user,omitempty"`
}

// CloudSyncEntry is the metadata header for a synced cloud config/document.
type CloudSyncEntry struct {
	ID          string         `json:"id"`
	AppID       string         `json:"app_id,omitempty"`
	Namespace   string         `json:"namespace,omitempty"`
	Name        string         `json:"name"`
	Category    string         `json:"category,omitempty"`
	SubCategory string         `json:"sub_category,omitempty"`
	Version     string         `json:"version"`
	Hash        string         `json:"hash"`
	Meta        map[string]any `json:"meta,omitempty"`
	UpdatedAt   string         `json:"updated_at,omitempty"`
	UpdatedBy   string         `json:"updated_by,omitempty"`
	Note        string         `json:"note,omitempty"`
}

// CloudSyncListResult holds the entries returned by CloudSyncAPI.List.
type CloudSyncListResult struct {
	AppID     string           `json:"app_id,omitempty"`
	Namespace string           `json:"namespace,omitempty"`
	Items     []CloudSyncEntry `json:"items"`
	CanWrite  bool             `json:"can_write"`
	Actor     string           `json:"actor,omitempty"`
}

// CloudSyncDoc holds both metadata and raw JSON content of a cloud config/document.
type CloudSyncDoc struct {
	Entry   CloudSyncEntry  `json:"entry"`
	Content json.RawMessage `json:"content"`
}

// CloudSyncPutRequest updates or creates a cloud config/document with optional CAS base_hash.
type CloudSyncPutRequest struct {
	Entry    CloudSyncEntry `json:"entry"`
	Content  any            `json:"content"`
	BaseHash string         `json:"base_hash,omitempty"`
	Force    bool           `json:"force,omitempty"`
}

// CloudSyncRevision describes a stored historical cloud revision snapshot.
type CloudSyncRevision struct {
	ID        string `json:"id"`
	AppID     string `json:"app_id,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	DocID     string `json:"doc_id,omitempty"`
	Version   string `json:"version"`
	Hash      string `json:"hash"`
	Note      string `json:"note,omitempty"`
	Author    string `json:"author,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// CloudSyncAPI provides platform-level per-app cloud config/document synchronization
// backed by ToolHub Host (/api/host/v1/cloudsync/...) and ToolHub Cloud Gateway.
type CloudSyncAPI struct {
	c *Client
}

// Status reports whether ToolHub Host cloud sync is available and logged in.
func (cs *CloudSyncAPI) Status(ctx context.Context) (CloudSyncStatus, error) {
	if cs == nil || cs.c == nil || !cs.c.Connected() {
		return CloudSyncStatus{}, nil
	}
	var out CloudSyncStatus
	if err := cs.doHost(ctx, http.MethodGet, "/api/host/v1/cloudsync/status", nil, &out); err != nil {
		return CloudSyncStatus{}, err
	}
	return out, nil
}

// List fetches all active synced document entries in the given namespace for the current app.
func (cs *CloudSyncAPI) List(ctx context.Context, namespace string) (CloudSyncListResult, error) {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return CloudSyncListResult{}, errors.New("命名空间不能为空")
	}
	var out CloudSyncListResult
	err := cs.doHost(ctx, http.MethodGet, "/api/host/v1/cloudsync/"+url.PathEscape(ns), nil, &out)
	return out, err
}

// Get fetches one synced document's metadata and raw JSON content.
func (cs *CloudSyncAPI) Get(ctx context.Context, namespace, docID string) (CloudSyncDoc, error) {
	ns := strings.TrimSpace(namespace)
	id := strings.TrimSpace(docID)
	if ns == "" || id == "" {
		return CloudSyncDoc{}, errors.New("命名空间和文档 ID 不能为空")
	}
	var out CloudSyncDoc
	err := cs.doHost(ctx, http.MethodGet, fmt.Sprintf("/api/host/v1/cloudsync/%s/%s", url.PathEscape(ns), url.PathEscape(id)), nil, &out)
	return out, err
}

// Put pushes a document version with optimistic lock (base_hash) protection.
func (cs *CloudSyncAPI) Put(ctx context.Context, namespace, docID string, req CloudSyncPutRequest) (CloudSyncEntry, error) {
	ns := strings.TrimSpace(namespace)
	id := strings.TrimSpace(docID)
	if ns == "" || id == "" {
		return CloudSyncEntry{}, errors.New("命名空间和文档 ID 不能为空")
	}
	var out struct {
		Entry CloudSyncEntry `json:"entry"`
	}
	err := cs.doHost(ctx, http.MethodPut, fmt.Sprintf("/api/host/v1/cloudsync/%s/%s", url.PathEscape(ns), url.PathEscape(id)), req, &out)
	return out.Entry, err
}

// Delete soft-deletes a synced document from the cloud center.
func (cs *CloudSyncAPI) Delete(ctx context.Context, namespace, docID string) error {
	ns := strings.TrimSpace(namespace)
	id := strings.TrimSpace(docID)
	if ns == "" || id == "" {
		return errors.New("命名空间和文档 ID 不能为空")
	}
	return cs.doHost(ctx, http.MethodDelete, fmt.Sprintf("/api/host/v1/cloudsync/%s/%s", url.PathEscape(ns), url.PathEscape(id)), nil, nil)
}

// ListRevisions returns recent cloud version snapshots for a synced document.
func (cs *CloudSyncAPI) ListRevisions(ctx context.Context, namespace, docID string) ([]CloudSyncRevision, error) {
	ns := strings.TrimSpace(namespace)
	id := strings.TrimSpace(docID)
	if ns == "" || id == "" {
		return nil, errors.New("命名空间和文档 ID 不能为空")
	}
	var out struct {
		Items []CloudSyncRevision `json:"items"`
	}
	err := cs.doHost(ctx, http.MethodGet, fmt.Sprintf("/api/host/v1/cloudsync/%s/%s/revisions", url.PathEscape(ns), url.PathEscape(id)), nil, &out)
	return out.Items, err
}

func (cs *CloudSyncAPI) doHost(ctx context.Context, method, path string, reqBody any, out any) error {
	if cs == nil || cs.c == nil || !cs.c.Connected() {
		return ErrNotHosted
	}
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, cs.c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set(hostTokenHeader, cs.c.token)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cs.c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errDoc struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errDoc)
		msg := strings.TrimSpace(errDoc.Error)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return errors.New(msg)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
