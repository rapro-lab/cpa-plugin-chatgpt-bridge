package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type AndroidClient struct {
	cfg        Config
	httpClient *http.Client
}

func NewAndroidClient(cfg Config) *AndroidClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if rawProxy := strings.TrimSpace(cfg.ProxyURL); rawProxy != "" {
		if parsed, err := url.Parse(rawProxy); err == nil {
			transport.Proxy = http.ProxyURL(parsed)
		}
	}
	return &AndroidClient{
		cfg: cfg,
		httpClient: &http.Client{
			Transport: transport,
		},
	}
}

func (c *AndroidClient) UpdateConfig(cfg Config) {
	c.cfg = cfg
	if tr, ok := c.httpClient.Transport.(*http.Transport); ok {
		if rawProxy := strings.TrimSpace(cfg.ProxyURL); rawProxy != "" {
			if parsed, err := url.Parse(rawProxy); err == nil {
				tr.Proxy = http.ProxyURL(parsed)
			}
		} else {
			tr.Proxy = http.ProxyFromEnvironment
		}
	}
}

func (c *AndroidClient) baseURL(token string) string {
	if strings.TrimSpace(token) != "" {
		if strings.TrimSpace(c.cfg.BaseURL) != "" {
			return strings.TrimRight(c.cfg.BaseURL, "/")
		}
		return DefaultAuthBaseURL
	}
	if strings.TrimSpace(c.cfg.AnonBaseURL) != "" {
		return strings.TrimRight(c.cfg.AnonBaseURL, "/")
	}
	return DefaultAnonBaseURL
}

func (c *AndroidClient) applyAndroidHeaders(req *http.Request, token string) {
	oaiDid := strings.TrimSpace(c.cfg.OAIDeviceID)
	if oaiDid == "" {
		oaiDid = NewUUID()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("OAI-Package-Name", "com.openai.chatgpt")
	req.Header.Set("OAI-Client-Type", "android")
	req.Header.Set("OAI-Device-Id", oaiDid)
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("X-Device-Tier", "high")

	if tok := strings.TrimSpace(token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-OpenAI-No-Http-Logging", "true")
	}
}

// CallConversation sends POST /conversation to the Android API (auth or anon).
func (c *AndroidClient) CallConversation(ctx context.Context, body AndroidRequestBody, token string) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal android request: %w", err)
	}

	timeout := c.cfg.UpstreamTimeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	// Note: caller owns resp.Body; cancel when request fails or after body is drained.
	endpoint := c.baseURL(token) + "/conversation"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		cancel()
		return nil, err
	}
	c.applyAndroidHeaders(req, token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnCloseReadCloser{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// FetchModels calls GET /models?iim=false to discover live ChatGPT Android models.
func (c *AndroidClient) FetchModels(ctx context.Context, token string) ([]AndroidModelEntry, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	endpoint := c.baseURL(token) + "/models?iim=false"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.applyAndroidHeaders(req, token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("fetch models failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var out struct {
		Models []AndroidModelEntry `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode models response: %w", err)
	}
	return out.Models, nil
}

// FetchConversation recovers an authenticated conversation if the SSE stream dropped early.
func (c *AndroidClient) FetchConversation(ctx context.Context, conversationID string, token string) (*AndroidConversation, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("conversation recovery requires auth token")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	endpoint := c.baseURL(token) + "/conversation/" + url.PathEscape(conversationID)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.applyAndroidHeaders(req, token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("conversation recovery failed (%d)", resp.StatusCode)
	}
	var conv AndroidConversation
	if err := json.NewDecoder(resp.Body).Decode(&conv); err != nil {
		return nil, err
	}
	return &conv, nil
}

// UploadTextAttachment uploads a UTF-8 text payload to ChatGPT Android's 3-step
// /backend-api/files flow (init -> Azure BlockBlob PUT -> uploaded confirmation)
// and returns the attachment metadata for message.metadata.attachments.
func (c *AndroidClient) UploadTextAttachment(ctx context.Context, filename string, content string, token string) (*AndroidAttachment, error) {
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("file upload requires auth token")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "context.txt"
	}
	data := []byte(content)
	fileSize := len(data)
	if fileSize == 0 {
		return nil, fmt.Errorf("cannot upload empty attachment")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	// Step 1: Request upload slot and signed blob URL
	initBody, err := json.Marshal(map[string]any{
		"file_name": filename,
		"file_size": fileSize,
		"use_case":  "my_files",
	})
	if err != nil {
		return nil, fmt.Errorf("marshal file init request: %w", err)
	}
	initEndpoint := c.baseURL(token) + "/files"
	initReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, initEndpoint, bytes.NewReader(initBody))
	if err != nil {
		return nil, err
	}
	c.applyAndroidHeaders(initReq, token)

	initResp, err := c.httpClient.Do(initReq)
	if err != nil {
		return nil, fmt.Errorf("file upload init request failed: %w", err)
	}
	initRaw, _ := io.ReadAll(io.LimitReader(initResp.Body, 8192))
	_ = initResp.Body.Close()
	if initResp.StatusCode < 200 || initResp.StatusCode >= 300 {
		return nil, fmt.Errorf("file upload init failed (%d): %s", initResp.StatusCode, strings.TrimSpace(string(initRaw)))
	}

	var initParsed struct {
		Status    string `json:"status"`
		FileID    string `json:"file_id"`
		UploadURL string `json:"upload_url"`
		ErrorCode string `json:"error_code"`
		ErrorMsg  string `json:"error_message"`
	}
	if err := json.Unmarshal(initRaw, &initParsed); err != nil {
		return nil, fmt.Errorf("decode file init response: %w", err)
	}
	if initParsed.Status != "success" || strings.TrimSpace(initParsed.FileID) == "" || strings.TrimSpace(initParsed.UploadURL) == "" {
		return nil, fmt.Errorf("file upload init rejected: status=%s code=%s", initParsed.Status, initParsed.ErrorCode)
	}

	// Step 2: PUT raw UTF-8 bytes to the signed storage URL (without Authorization header)
	putReq, err := http.NewRequestWithContext(reqCtx, http.MethodPut, initParsed.UploadURL, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("build blob upload request: %w", err)
	}
	putReq.Header.Set("x-ms-blob-type", "BlockBlob")
	putReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
	putReq.ContentLength = int64(fileSize)

	putResp, err := c.httpClient.Do(putReq)
	if err != nil {
		return nil, fmt.Errorf("blob upload failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(putResp.Body, 2048))
	_ = putResp.Body.Close()
	if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
		return nil, fmt.Errorf("blob upload rejected (%d)", putResp.StatusCode)
	}

	// Step 3: Notify ChatGPT backend that upload is complete
	doneEndpoint := c.baseURL(token) + "/files/" + url.PathEscape(initParsed.FileID) + "/uploaded"
	doneReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, doneEndpoint, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	c.applyAndroidHeaders(doneReq, token)

	doneResp, err := c.httpClient.Do(doneReq)
	if err != nil {
		return nil, fmt.Errorf("file uploaded confirmation failed: %w", err)
	}
	doneRaw, _ := io.ReadAll(io.LimitReader(doneResp.Body, 4096))
	_ = doneResp.Body.Close()
	if doneResp.StatusCode < 200 || doneResp.StatusCode >= 300 {
		return nil, fmt.Errorf("file uploaded confirmation rejected (%d): %s", doneResp.StatusCode, strings.TrimSpace(string(doneRaw)))
	}

	var doneParsed struct {
		Status    string `json:"status"`
		FileName  string `json:"file_name"`
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(doneRaw, &doneParsed); err != nil {
		return nil, fmt.Errorf("decode file uploaded response: %w", err)
	}
	if doneParsed.Status != "success" {
		return nil, fmt.Errorf("file uploaded confirmation status=%s code=%s", doneParsed.Status, doneParsed.ErrorCode)
	}

	outName := strings.TrimSpace(doneParsed.FileName)
	if outName == "" {
		outName = filename
	}
	tokSize := fileSize / 4
	if tokSize < 1 {
		tokSize = 1
	}
	return &AndroidAttachment{
		ID:            initParsed.FileID,
		Name:          outName,
		Size:          fileSize,
		MimeType:      "text/plain",
		FileTokenSize: tokSize,
	}, nil
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
