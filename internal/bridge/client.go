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

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
