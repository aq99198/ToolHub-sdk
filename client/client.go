package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("云端网关返回 HTTP %d", e.StatusCode)
}

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

type WhoamiResponse struct {
	OK   bool `json:"ok"`
	User struct {
		ID           int64  `json:"id"`
		Username     string `json:"username"`
		DisplayName  string `json:"display_name"`
		Organization string `json:"organization"`
		IsAdmin      bool   `json:"is_admin"`
	} `json:"user"`
	Token struct {
		ID             string   `json:"id"`
		Name           string   `json:"name"`
		Prefix         string   `json:"prefix"`
		Scopes         []string `json:"scopes"`
		AllowedToolIDs []string `json:"allowed_tool_ids"`
		ExpiresAt      string   `json:"expires_at"`
	} `json:"token"`
	Policy struct {
		AutoApprovePublish   bool   `json:"auto_approve_publish"`
		RequirePublishReview bool   `json:"require_publish_review"`
		MaxPackageMB         int    `json:"max_package_mb"`
		DefaultVisibility    string `json:"default_visibility"`
	} `json:"policy"`
	OwnedTools []struct {
		ToolID string `json:"tool_id"`
		Role   string `json:"role"`
	} `json:"owned_tools"`
}

type RemoteTool struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Category    string `json:"category"`
	PackageType string `json:"package_type"`
	SHA256      string `json:"sha256"`
	UpdatedAt   string `json:"updated_at"`
	Role        string `json:"role"`
}

type PrepareRequest struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Category         string   `json:"category,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Summary          string   `json:"summary,omitempty"`
	Notes            string   `json:"notes,omitempty"`
	Changelog        string   `json:"changelog,omitempty"`
	Author           string   `json:"author,omitempty"`
	Visibility       string   `json:"visibility,omitempty"`
	RequireReview    bool     `json:"require_review,omitempty"`
	PackageType       string   `json:"package_type,omitempty"`
	Compressed        string   `json:"compressed,omitempty"`
	Entry             string   `json:"entry,omitempty"`
	TargetPlatform    string   `json:"target_platform,omitempty"`
	DeclaredPlatforms []string `json:"declared_platforms,omitempty"`
	RunAsAdmin        bool     `json:"run_as_admin,omitempty"`
	RequiredRuntimes []string `json:"required_runtimes,omitempty"`
	OriginalFilename string   `json:"original_filename"`
	RawSHA256        string   `json:"raw_sha256"`
	FileSize         int64    `json:"file_size"`
}

type PreviousRelease struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type PrepareResponse struct {
	OK                 bool             `json:"ok"`
	SubmissionID       string           `json:"submission_id"`
	UploadURL          string           `json:"upload_url"`
	PatchUploadURL     string           `json:"patch_upload_url,omitempty"`
	CommitURL          string           `json:"commit_url"`
	Previous           *PreviousRelease `json:"previous,omitempty"`
	Visibility         string           `json:"visibility,omitempty"`
	RequireReview      bool             `json:"require_review,omitempty"`
	AutoApprovePublish bool             `json:"auto_approve_publish"`
	MaxBytes           int64            `json:"max_bytes"`
}

type DeployTokenResponse struct {
	OK    bool   `json:"ok"`
	Token string `json:"token"`
	Item  struct {
		ID          int64  `json:"id"`
		ToolID      string `json:"tool_id"`
		Name        string `json:"name"`
		TokenPrefix string `json:"token_prefix"`
		ExpiresAt   string `json:"expires_at"`
		CreatedBy   string `json:"created_by"`
		CreatedAt   string `json:"created_at"`
	} `json:"item"`
}

type CommitResponse struct {
	OK           bool           `json:"ok"`
	Status       string         `json:"status"` // approved | pending
	AutoApproved bool           `json:"auto_approved"`
	Visibility   string         `json:"visibility,omitempty"`
	SubmissionID string         `json:"submission_id"`
	Message      string         `json:"message"`
	Tool         map[string]any `json:"tool,omitempty"`
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Cache-Control", "no-cache")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	resp, err := c.HTTPClient.Do(req)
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
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &ep)
		return &APIError{StatusCode: resp.StatusCode, Code: ep.Code, Message: ep.Error}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("解析网关响应失败: %w", err)
		}
	}
	return nil
}

func (c *Client) Whoami(ctx context.Context) (*WhoamiResponse, error) {
	var resp WhoamiResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/dev/whoami", nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) ListTools(ctx context.Context) ([]RemoteTool, error) {
	var resp struct {
		OK    bool         `json:"ok"`
		Tools []RemoteTool `json:"tools"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/dev/tools", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Tools, nil
}

func (c *Client) CreateDeployToken(ctx context.Context, toolID, name string, expiresDays int) (*DeployTokenResponse, error) {
	var resp DeployTokenResponse
	body := map[string]any{
		"name":         name,
		"expires_days": expiresDays,
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/dev/tools/"+url.PathEscape(toolID)+"/deploy-tokens", body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) Publish(ctx context.Context, prepReq PrepareRequest, filePath string, onProgress func(sent, total int64)) (*CommitResponse, error) {
	return c.PublishWithPatch(ctx, prepReq, filePath, nil, onProgress)
}

func (c *Client) PublishWithPatch(
	ctx context.Context,
	prepReq PrepareRequest,
	filePath string,
	buildPatch func(prevVersion, prevSHA string) (patchPath string, cleanup func(), err error),
	onProgress func(sent, total int64),
) (*CommitResponse, error) {
	fi, err := os.Stat(filePath)
	if err != nil {
		return nil, fmt.Errorf("读取待上传文件失败: %w", err)
	}
	prepReq.FileSize = fi.Size()

	var prepResp PrepareResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/dev/publish/prepare", prepReq, &prepResp); err != nil {
		return nil, err
	}

	if err := c.uploadFileStream(ctx, prepResp.SubmissionID, filePath, fi.Size(), onProgress); err != nil {
		return nil, err
	}

	if buildPatch != nil && prepResp.Previous != nil && prepResp.Previous.SHA256 != "" && !strings.EqualFold(prepResp.Previous.SHA256, prepReq.RawSHA256) {
		if patchPath, cleanup, pErr := buildPatch(prepResp.Previous.Version, prepResp.Previous.SHA256); pErr == nil && patchPath != "" {
			if cleanup != nil {
				defer cleanup()
			}
			_ = c.uploadPatchStream(ctx, prepResp.SubmissionID, prepResp.Previous.Version, prepResp.Previous.SHA256, patchPath)
		}
	}

	var commitResp CommitResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/dev/publish/commit/"+prepResp.SubmissionID, map[string]any{}, &commitResp); err != nil {
		return nil, err
	}
	return &commitResp, nil
}

func (c *Client) uploadPatchStream(ctx context.Context, subID, fromVersion, fromSHA, patchPath string) error {
	fi, err := os.Stat(patchPath)
	if err != nil {
		return err
	}
	f, err := os.Open(patchPath)
	if err != nil {
		return err
	}
	defer f.Close()

	u := fmt.Sprintf("%s/api/dev/publish/patch/%s?from_version=%s&from_sha256=%s",
		c.BaseURL, url.PathEscape(subID), url.QueryEscape(fromVersion), url.QueryEscape(fromSHA))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, f)
	if err != nil {
		return err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/octet-stream")

	uploadClient := &http.Client{Timeout: 5 * time.Minute}
	resp, err := uploadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return fmt.Errorf("上传差分补丁失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

type progressReader struct {
	r          io.Reader
	total      int64
	sent       int64
	onProgress func(sent, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.sent += int64(n)
		if p.onProgress != nil {
			p.onProgress(p.sent, p.total)
		}
	}
	return n, err
}

func (c *Client) uploadFileStream(ctx context.Context, subID, filePath string, totalSize int64, onProgress func(sent, total int64)) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	body := io.Reader(f)
	if onProgress != nil {
		body = &progressReader{r: f, total: totalSize, onProgress: onProgress}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.BaseURL+"/api/dev/publish/upload/"+subID, body)
	if err != nil {
		return err
	}
	req.ContentLength = totalSize
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/octet-stream")

	uploadClient := &http.Client{Timeout: 10 * time.Minute}
	resp, err := uploadClient.Do(req)
	if err != nil {
		return fmt.Errorf("上传二进制包失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var ep struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &ep)
		return &APIError{StatusCode: resp.StatusCode, Code: ep.Code, Message: ep.Error}
	}
	return nil
}
