package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge/tools"
)

// Runtime bundles the Android client, model catalog, session store, account pool, and live settings.
type Runtime struct {
	Cfg      Config
	Client   *AndroidClient
	Catalog  *ModelCatalog
	Sessions *SessionStore
	Accounts *AccountStore
	Settings *SettingsStore
}

func NewRuntime(cfg Config) *Runtime {
	return &Runtime{
		Cfg:      cfg,
		Client:   NewAndroidClient(cfg),
		Catalog:  NewModelCatalog(),
		Sessions: NewSessionStore(cfg.DataDir),
		Accounts: NewAccountStore(cfg.DataDir),
		Settings: NewSettingsStore(cfg.DataDir),
	}
}

// ExecutionResult holds the parsed Android upstream turn result.
type ExecutionResult struct {
	Text           string
	ConversationID string
	MessageID      string
	Model          string
	FinishReason   string
	ToolCalls      []ToolCall
	Usage          Usage
}

type sseResult struct {
	FullText       string
	ConversationID string
	MessageID      string
	Finished       bool
	UpstreamError  string
}

// StreamCallback is invoked on incremental text deltas when streaming non-tool responses.
type StreamCallback func(delta string) error

// ExecuteChatCompletion runs an OpenAI Chat Completions request against the ChatGPT Android API.
func (r *Runtime) ExecuteChatCompletion(
	ctx context.Context,
	req OpenAIRequest,
	headers http.Header,
	pinnedAccountID string,
	stream bool,
	onDelta StreamCallback,
) (*ExecutionResult, int, error) {
	if len(req.Messages) == 0 {
		return nil, http.StatusBadRequest, fmt.Errorf("no messages provided")
	}

	model := strings.TrimSpace(req.Model)
	if model == "" || !r.Catalog.Has(model) {
		model = DefaultModel
		req.Model = model
	}

	settings := r.Settings.Get()
	tr := TranslateOpenAItoAndroidWithSettings(req, r.Cfg, settings)
	androidBody := tr.Body
	funcSpecs := tr.FuncSpecs
	toolsSig := tools.StableSignature(funcSpecs)
	forcedName := tools.ForcedToolName(req.ToolChoice)
	hasTools := len(funcSpecs) > 0

	// Session affinity resolution
	hint := firstNonEmpty(
		req.User,
		headerValue(headers, "X-OpenCode-Session"),
		headerValue(headers, "X-Session-Id"),
		headerValue(headers, "X-Client-Session"),
		headerValue(headers, "X-Session-Affinity"),
	)
	forceFresh := strings.EqualFold(headerValue(headers, "X-Start-Fresh"), "true")
	sessionKey := ComputeSessionKey(req.Messages, toolsSig, model, hint)

	unlock := r.Sessions.LockKey(sessionKey)
	defer unlock()

	if forceFresh {
		r.Sessions.Delete(sessionKey)
	}

	truncatedPrompt := ""
	if len(androidBody.Messages) > 0 && len(androidBody.Messages[0].Content.Parts) > 0 {
		truncatedPrompt = androidBody.Messages[0].Content.Parts[0]
	}
	fullPrompt := tr.FullPrompt
	exceededLimit := tr.Truncated
	isContinuation := false

	if convID, parentID := ParseConversationID(req.User); convID != "" {
		androidBody.ConversationID = &convID
		if parentID != "" {
			androidBody.ParentMessageID = parentID
		}
	} else if stored, ok := r.Sessions.Get(sessionKey); ok && !forceFresh {
		if stored.ToolsSignature == toolsSig {
			convID := stored.ConversationID
			androidBody.ConversationID = &convID
			androidBody.ParentMessageID = stored.MessageID
			contTrunc, contFull, contWasTruncated := BuildContinuationTextWithFull(req.Messages, settings.MaxPromptChars, funcSpecs, req.ToolChoice)
			if contTrunc != "" && len(androidBody.Messages) > 0 {
				androidBody.Messages[0].Content.Parts = []string{contTrunc}
				truncatedPrompt = contTrunc
				fullPrompt = contFull
				exceededLimit = contWasTruncated
				isContinuation = true
			}
		} else {
			r.Sessions.Delete(sessionKey)
		}
	}

	attachmentFilename := "context.txt"
	if isContinuation {
		attachmentFilename = "continuation.txt"
	}

	// prepareBodyForToken builds a per-attempt AndroidRequestBody.
	// In attachment mode with an authenticated token and an oversized prompt,
	// it uploads the full prompt as a .txt attachment; on any error or when
	// anonymous, it falls back cleanly to the safe truncated prompt.
	prepareBodyForToken := func(base AndroidRequestBody, tok string) (AndroidRequestBody, string) {
		body := base
		if len(base.Messages) > 0 {
			msgs := make([]AndroidMessage, len(base.Messages))
			copy(msgs, base.Messages)
			msgs[0].Content.Parts = []string{truncatedPrompt}
			msgs[0].Metadata = nil
			body.Messages = msgs
		}
		usedPrompt := truncatedPrompt
		if settings.LargePromptMode == LargePromptModeAttachment && exceededLimit && strings.TrimSpace(tok) != "" && strings.TrimSpace(fullPrompt) != "" && len(body.Messages) > 0 {
			if att, upErr := r.Client.UploadTextAttachment(ctx, attachmentFilename, fullPrompt, tok); upErr == nil && att != nil {
				body.Messages[0].Content.Parts = []string{BuildAttachmentWrapperPrompt(att.Name, isContinuation)}
				body.Messages[0].Metadata = &AndroidMessageMetadata{
					Attachments: []AndroidAttachment{*att},
				}
				usedPrompt = fullPrompt
			}
		}
		return body, usedPrompt
	}

	// Select credential or fall back to anonymous mode
	account, hasAcc := r.Accounts.PickReadyForModel(pinnedAccountID, model)
	token := ""
	if hasAcc {
		token = account.AccessToken
	} else if !r.Cfg.AnonFallback {
		return nil, http.StatusUnauthorized, fmt.Errorf("no active ChatGPT account synced and anonymous fallback is disabled")
	}

	attemptBody, promptText := prepareBodyForToken(androidBody, token)
	resp, err := r.Client.CallConversation(ctx, attemptBody, token)
	if err != nil {
		return nil, http.StatusBadGateway, fmt.Errorf("upstream request failed: %w", err)
	}

	// If authenticated request returned 401/403/429, mark cooldown and optionally retry anon
	if hasAcc && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		cooldown := 2 * time.Minute
		if resp.StatusCode == http.StatusUnauthorized {
			cooldown = 15 * time.Minute
		}
		errReason := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawErr)))
		if resp.StatusCode == http.StatusTooManyRequests {
			r.Accounts.MarkModelCooldown(account.ID, model, cooldown, errReason)
		} else {
			r.Accounts.MarkCooldown(account.ID, cooldown, errReason)
		}

		// Try another ready account first
		if nextAcc, ok := r.Accounts.PickReadyForModel("", model); ok && nextAcc.ID != account.ID {
			account = nextAcc
			token = nextAcc.AccessToken
			attemptBody, promptText = prepareBodyForToken(androidBody, token)
			resp, err = r.Client.CallConversation(ctx, attemptBody, token)
			if err != nil {
				return nil, http.StatusBadGateway, fmt.Errorf("upstream retry failed: %w", err)
			}
		} else if r.Cfg.AnonFallback {
			token = ""
			hasAcc = false
			// Anon cannot continue an authenticated conversation ID or use uploaded attachments
			anonBase := androidBody
			anonBase.ConversationID = nil
			anonBase.ParentMessageID = NewUUID()
			attemptBody, promptText = prepareBodyForToken(anonBase, "")
			resp, err = r.Client.CallConversation(ctx, attemptBody, "")
			if err != nil {
				return nil, http.StatusBadGateway, fmt.Errorf("anonymous fallback failed: %w", err)
			}
		} else {
			return nil, resp.StatusCode, fmt.Errorf("upstream error (%d): %s", resp.StatusCode, strings.TrimSpace(string(rawErr)))
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, resp.StatusCode, fmt.Errorf("upstream ChatGPT error (%d): %s", resp.StatusCode, strings.TrimSpace(string(rawErr)))
	}

	// When tools are declared, buffer output so we can parse & validate <tool_call> tags cleanly
	var deltaFn StreamCallback
	if stream && !hasTools && onDelta != nil {
		deltaFn = onDelta
	}

	parsed, err := consumeAndroidSSE(resp.Body, deltaFn)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}

	// Conversation recovery if stream terminated early and we have auth + conversation_id
	if !parsed.Finished && token != "" && parsed.ConversationID != "" {
		if recovered, recErr := r.Client.FetchConversation(ctx, parsed.ConversationID, token); recErr == nil && recovered != nil {
			if recText, recMsgID := extractLatestAssistantText(recovered); len(recText) > len(parsed.FullText) {
				if deltaFn != nil && strings.HasPrefix(recText, parsed.FullText) {
					_ = deltaFn(recText[len(parsed.FullText):])
				}
				parsed.FullText = recText
				if recMsgID != "" {
					parsed.MessageID = recMsgID
				}
			}
		}
	}

	if parsed.UpstreamError != "" && parsed.FullText == "" {
		status := classifyUpstreamSSEError(parsed.UpstreamError)
		if hasAcc {
			switch status {
			case http.StatusTooManyRequests:
				r.Accounts.MarkModelCooldown(account.ID, model, 2*time.Minute, parsed.UpstreamError)
			case http.StatusUnauthorized:
				r.Accounts.MarkCooldown(account.ID, 15*time.Minute, parsed.UpstreamError)
			}
		}
		return nil, status, fmt.Errorf("upstream error: %s", parsed.UpstreamError)
	}

	if parsed.ConversationID != "" && parsed.MessageID != "" {
		r.Sessions.Set(sessionKey, SessionEntry{
			ConversationID: parsed.ConversationID,
			MessageID:      parsed.MessageID,
			ToolsSignature: toolsSig,
			Model:          model,
		})
	}

	result := &ExecutionResult{
		Text:           parsed.FullText,
		ConversationID: parsed.ConversationID,
		MessageID:      parsed.MessageID,
		Model:          model,
		FinishReason:   "stop",
		Usage:          BuildUsage(promptText, parsed.FullText),
	}

	if hasTools {
		candidates := tools.ParseToolCalls(parsed.FullText, NewUUID)
		if len(candidates) == 0 {
			candidates = tools.ParseBareToolCall(parsed.FullText, NewUUID)
		}
		valid, _ := tools.ValidateBatch(candidates, funcSpecs, forcedName)
		if len(valid) > 0 {
			result.FinishReason = "tool_calls"
			result.Text = tools.StripToolCallMarkup(parsed.FullText)
			result.ToolCalls = make([]ToolCall, 0, len(valid))
			for idx, c := range valid {
				i := idx
				result.ToolCalls = append(result.ToolCalls, ToolCall{
					Index: &i,
					ID:    c.ID,
					Type:  "function",
					Function: ToolCallFunction{
						Name:      c.Name,
						Arguments: c.Arguments,
					},
				})
			}
		}
	}

	return result, http.StatusOK, nil
}

func consumeAndroidSSE(body io.Reader, onDelta StreamCallback) (sseResult, error) {
	var res sseResult
	scanner := bufio.NewScanner(body)
	// Allow large SSE lines (up to 4 MiB)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			res.Finished = true
			break
		}
		if data == "" {
			continue
		}
		var evt AndroidSSEEvent
		if err := json.Unmarshal([]byte(data), &evt); err != nil {
			continue
		}
		if evt.ConversationID != "" {
			res.ConversationID = evt.ConversationID
		}
		if evt.Error != nil {
			res.UpstreamError = fmt.Sprintf("%v", evt.Error)
		}
		if evt.Message == nil {
			continue
		}
		msg := evt.Message
		if msg.Author == nil || msg.Author.Role != "assistant" {
			continue
		}
		if msg.ID != "" {
			res.MessageID = msg.ID
		}
		if msg.Content != nil && len(msg.Content.Parts) > 0 {
			text := extractStringParts(msg.Content.Parts)
			if len(text) > len(res.FullText) && strings.HasPrefix(text, res.FullText) {
				delta := text[len(res.FullText):]
				res.FullText = text
				if onDelta != nil && delta != "" {
					if err := onDelta(delta); err != nil {
						return res, err
					}
				}
			} else if len(text) > len(res.FullText) {
				// Non-prefix replacement (rare edge case)
				delta := text
				res.FullText = text
				if onDelta != nil && delta != "" {
					if err := onDelta(delta); err != nil {
						return res, err
					}
				}
			}
		}
		if msg.Status == "finished_successfully" || (msg.EndTurn != nil && *msg.EndTurn) {
			res.Finished = true
		}
	}
	if err := scanner.Err(); err != nil {
		return res, fmt.Errorf("read upstream sse: %w", err)
	}
	return res, nil
}

func extractStringParts(parts []json.RawMessage) string {
	var out []string
	for _, raw := range parts {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			out = append(out, s)
		}
	}
	return strings.Join(out, "")
}

func extractLatestAssistantText(conv *AndroidConversation) (string, string) {
	if conv == nil || len(conv.Mapping) == 0 {
		return "", ""
	}
	if node, ok := conv.Mapping[conv.CurrentNode]; ok && node.Message != nil && node.Message.Author != nil && node.Message.Author.Role == "assistant" {
		if node.Message.Content != nil {
			return extractStringParts(node.Message.Content.Parts), node.Message.ID
		}
	}
	return "", ""
}

func headerValue(h http.Header, key string) string {
	if h == nil {
		return ""
	}
	return strings.TrimSpace(h.Get(key))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// FormatOpenAISSE formats an OpenAIChunk as an SSE data frame.
func FormatOpenAISSE(v any) []byte {
	raw, _ := json.Marshal(v)
	out := make([]byte, 0, len(raw)+8)
	out = append(out, "data: "...)
	out = append(out, raw...)
	out = append(out, '\n', '\n')
	return out
}

// BuildOpenAIResponse constructs a non-streaming OpenAI chat.completion payload.
func BuildOpenAIResponse(reqID string, created int64, res *ExecutionResult) OpenAIChatResponse {
	var contentPtr *string
	if res.Text != "" || len(res.ToolCalls) == 0 {
		txt := res.Text
		contentPtr = &txt
	}
	var fp string
	if res.ConversationID != "" {
		b, _ := json.Marshal(map[string]string{
			"conversation_id": res.ConversationID,
			"message_id":      res.MessageID,
		})
		fp = string(b)
	}
	usage := res.Usage
	return OpenAIChatResponse{
		ID:      reqID,
		Object:  "chat.completion",
		Created: created,
		Model:   res.Model,
		Choices: []OpenAIChoice{
			{
				Index: 0,
				Message: OpenAIRespMessage{
					Role:      "assistant",
					Content:   contentPtr,
					ToolCalls: res.ToolCalls,
				},
				FinishReason: res.FinishReason,
			},
		},
		Usage:             &usage,
		SystemFingerprint: fp,
	}
}

// classifyUpstreamSSEError maps localized or English ChatGPT SSE error messages
// to the appropriate HTTP status code so CPA handles cooldowns and retries accurately.
func classifyUpstreamSSEError(msg string) int {
	lower := strings.ToLower(strings.TrimSpace(msg))
	if lower == "" {
		return http.StatusBadGateway
	}
	rateLimitPatterns := []string{
		"chegou ao limite",
		"atingiu o limite",
		"limite de uso",
		"tente novamente mais tarde",
		"rate limit",
		"too many requests",
		"usage limit",
		"usage cap",
		"cap reached",
		"you've reached",
		"you have reached",
		"reached our limit",
		"reached your",
		"try again later",
		"quota",
	}
	for _, pat := range rateLimitPatterns {
		if strings.Contains(lower, pat) {
			return http.StatusTooManyRequests
		}
	}
	tooLongPatterns := []string{
		"message_length_exceeds_limit",
		"longa demais",
		"too long",
		"maximum context",
		"context length",
	}
	for _, pat := range tooLongPatterns {
		if strings.Contains(lower, pat) {
			return http.StatusRequestEntityTooLarge
		}
	}
	authPatterns := []string{
		"unauthorized",
		"token expired",
		"invalid token",
		"session expired",
		"sessão expirada",
		"authentication",
	}
	for _, pat := range authPatterns {
		if strings.Contains(lower, pat) {
			return http.StatusUnauthorized
		}
	}
	return http.StatusBadGateway
}
