package bridge

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge/tools"
)

func TestTranslateOpenAItoAndroid_NewConversation(t *testing.T) {
	cfg := DefaultConfig("")
	req := OpenAIRequest{
		Model: "gpt-5-3",
		Messages: []OpenAIMessage{
			{Role: "system", Content: json.RawMessage(`"You are concise."`)},
			{Role: "user", Content: json.RawMessage(`"Hello world"`)},
		},
	}

	body, specs := TranslateOpenAItoAndroid(req, cfg)
	if body.ConversationID != nil {
		t.Fatalf("expected nil conversation_id for new conversation, got %v", *body.ConversationID)
	}
	if body.Model != "gpt-5-3" {
		t.Fatalf("expected model gpt-5-3, got %s", body.Model)
	}
	if len(specs) != 0 {
		t.Fatalf("expected 0 tool specs, got %d", len(specs))
	}
	if len(body.Messages) != 1 || len(body.Messages[0].Content.Parts) != 1 {
		t.Fatalf("expected single message with 1 part")
	}
	text := body.Messages[0].Content.Parts[0]
	if !strings.Contains(text, "You are concise.") || !strings.Contains(text, "Hello world") {
		t.Fatalf("translated prompt missing expected content: %q", text)
	}

	// Verify conversation_id serializes as JSON null, not omitted.
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if !strings.Contains(string(raw), `"conversation_id":null`) {
		t.Fatalf("expected conversation_id:null in JSON, got %s", string(raw))
	}
}

func TestParseAndValidateToolCalls(t *testing.T) {
	specs := []tools.Spec{
		{
			Name:        "read_file",
			Description: "Read a file from disk",
			Parameters: map[string]any{
				"type":     "object",
				"required": []any{"path"},
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
			},
		},
	}

	text := "Let me check that file.\n<tool_call>{\"name\":\"read_file\",\"arguments\":{\"path\":\"README.md\"}}</tool_call>"
	parsed := tools.ParseToolCalls(text, NewUUID)
	if len(parsed) != 1 {
		t.Fatalf("expected 1 parsed tool call, got %d", len(parsed))
	}
	valid, errs := tools.ValidateBatch(parsed, specs, "")
	if len(errs) != 0 || len(valid) != 1 {
		t.Fatalf("expected 1 valid tool call, got valid=%d errs=%v", len(valid), errs)
	}
	if valid[0].Name != "read_file" {
		t.Fatalf("expected read_file, got %s", valid[0].Name)
	}
	stripped := tools.StripToolCallMarkup(text)
	if strings.Contains(stripped, "<tool_call>") || !strings.Contains(stripped, "Let me check that file.") {
		t.Fatalf("unexpected stripped text: %q", stripped)
	}
}

func TestConsumeAndroidSSE(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"conversation_id":"conv-1","message":{"id":"msg-1","author":{"role":"assistant"},"content":{"parts":["Hel"]},"status":"in_progress"}}`,
		``,
		`data: {"conversation_id":"conv-1","message":{"id":"msg-1","author":{"role":"assistant"},"content":{"parts":["Hello world"]},"status":"finished_successfully","end_turn":true}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	var deltas []string
	res, err := consumeAndroidSSE(strings.NewReader(sse), func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil {
		t.Fatalf("consumeAndroidSSE failed: %v", err)
	}
	if res.FullText != "Hello world" {
		t.Fatalf("expected FullText 'Hello world', got %q", res.FullText)
	}
	if res.ConversationID != "conv-1" || res.MessageID != "msg-1" || !res.Finished {
		t.Fatalf("unexpected SSE metadata: %+v", res)
	}
	if strings.Join(deltas, "") != "Hello world" {
		t.Fatalf("expected concatenated deltas 'Hello world', got %q", strings.Join(deltas, ""))
	}
}

func TestInspectJWTAndAccountStore(t *testing.T) {
	exp := time.Now().Add(2 * time.Hour).Unix()
	claims, _ := json.Marshal(map[string]any{
		"exp": exp,
		"https://api.openai.com/profile": map[string]any{
			"email": "user@example.com",
		},
	})
	fakeJWT := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"

	email, expiresAt := InspectJWT(fakeJWT)
	if email != "user@example.com" {
		t.Fatalf("expected email user@example.com, got %q", email)
	}
	if expiresAt.Unix() != exp {
		t.Fatalf("expected exp %d, got %d", exp, expiresAt.Unix())
	}

	store := NewAccountStore(t.TempDir())
	rec, action := store.UpsertToken(fakeJWT, "", "", "extension-http")
	if action != "added" || rec.Email != "user@example.com" || !rec.IsReady() {
		t.Fatalf("unexpected upsert result: action=%s rec=%+v", action, rec)
	}
	_, action2 := store.UpsertToken(fakeJWT, "", "", "extension-http")
	if action2 != "updated" {
		t.Fatalf("expected updated on second upsert, got %s", action2)
	}
}

func TestEffectiveInputTokenLimit(t *testing.T) {
	cases := []struct {
		in   int64
		want int64
	}{
		{262144, SafeSingleTurnInputTokens},
		{34834, SafeSingleTurnInputTokens},
		{0, SafeSingleTurnInputTokens},
		{20000, 20000},
		{8191, 8191},
	}
	for _, tc := range cases {
		if got := EffectiveInputTokenLimit(tc.in); got != tc.want {
			t.Fatalf("EffectiveInputTokenLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestTranslateAndContinuationLimits(t *testing.T) {
	cfg := DefaultConfig("")
	if cfg.ToolContinuationMaxChars != 72000 {
		t.Fatalf("expected DefaultConfig.ToolContinuationMaxChars=72000, got %d", cfg.ToolContinuationMaxChars)
	}

	// 50k chars should pass through without premature 12k truncation
	mid := strings.Repeat("a", 50000)
	midJSON, _ := json.Marshal(mid)
	reqMid := OpenAIRequest{
		Model:    "gpt-5.6-terra-wm",
		Messages: []OpenAIMessage{{Role: "user", Content: midJSON}},
	}
	bodyMid, _ := TranslateOpenAItoAndroid(reqMid, cfg)
	if len(bodyMid.Messages[0].Content.Parts[0]) != 50000 {
		t.Fatalf("expected 50000 chars preserved, got %d", len(bodyMid.Messages[0].Content.Parts[0]))
	}
	contMid := BuildContinuationText(reqMid.Messages, cfg.ToolContinuationMaxChars, nil, nil)
	if len(contMid) != 50000 {
		t.Fatalf("expected 50000 continuation chars preserved, got %d", len(contMid))
	}

	// 90k chars should be clamped safely below the 80k upstream limit
	big := strings.Repeat("b", 90000)
	bigJSON, _ := json.Marshal(big)
	reqBig := OpenAIRequest{
		Model:    "gpt-5.6-terra-wm",
		Messages: []OpenAIMessage{{Role: "user", Content: bigJSON}},
	}
	bodyBig, _ := TranslateOpenAItoAndroid(reqBig, cfg)
	if got := len(bodyBig.Messages[0].Content.Parts[0]); got > 72050 {
		t.Fatalf("expected single-turn prompt clamped near 72000, got %d", got)
	}
	contBig := BuildContinuationText(reqBig.Messages, 0, nil, nil)
	if got := len(contBig); got > 72050 {
		t.Fatalf("expected continuation prompt clamped near 72000, got %d", got)
	}
}

func TestClassifyUpstreamSSEError(t *testing.T) {
	cases := []struct {
		msg  string
		want int
	}{
		{"Você chegou ao limite. Tente novamente mais tarde.", http.StatusTooManyRequests},
		{"You've reached our limit of messages per hour. Please try again later.", http.StatusTooManyRequests},
		{"A mensagem enviada era longa demais. Recarregue a conversa e tente novamente.", http.StatusRequestEntityTooLarge},
		{"Token expired, please sign in again.", http.StatusUnauthorized},
		{"unexpected internal stream failure", http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := classifyUpstreamSSEError(tc.msg); got != tc.want {
			t.Fatalf("classifyUpstreamSSEError(%q) = %d, want %d", tc.msg, got, tc.want)
		}
	}
}

func TestAccountStorePerModelCooldown(t *testing.T) {
	store := NewAccountStore("")
	rec, _ := store.UpsertToken("fake-jwt-token", "user@example.com", "main", "manual")

	store.MarkModelCooldown(rec.ID, "gpt-6", 2*time.Minute, "rate limit on gpt-6")

	if _, ok := store.PickReadyForModel(rec.ID, "gpt-6"); ok {
		t.Fatal("expected account to be in cooldown for gpt-6")
	}
	if _, ok := store.PickReadyForModel(rec.ID, "gpt-6-mini"); !ok {
		t.Fatal("expected account to remain ready for sibling model gpt-6-mini")
	}

	store.ClearCooldowns()
	if _, ok := store.PickReadyForModel(rec.ID, "gpt-6"); !ok {
		t.Fatal("expected ClearCooldowns to clear per-model cooldown")
	}
}

func TestModelCatalogLiveSyncReplacesBundledAndFiltersGates(t *testing.T) {
	cat := NewModelCatalog()
	if cat.HasLiveSync() {
		t.Fatal("expected HasLiveSync=false before remote sync")
	}
	if cat.Has("gpt-5-3") || cat.Has("o3") {
		t.Fatal("expected legacy slugs removed from bundled fallback catalog")
	}
	if !cat.Has("gpt-6-mini") {
		t.Fatal("expected active bundled model gpt-6-mini before live sync")
	}

	// Empty or internal-only remote response must preserve existing catalog
	cat.UpsertRemote([]AndroidModelEntry{
		{Slug: "chatgpt_alpha_model_external_access_reserved_gate_12", MaxTokens: 262144},
	})
	if cat.HasLiveSync() || !cat.Has("gpt-6-mini") {
		t.Fatal("expected internal-only remote list to preserve existing catalog")
	}

	// Live sync replaces bundled models with only live non-internal models
	cat.UpsertRemote([]AndroidModelEntry{
		{Slug: "gpt-6", Title: "GPT-6", MaxTokens: 34834},
		{Slug: "gpt-6-t-mini", Title: "GPT-6 Thinking Mini", MaxTokens: 262144},
		{Slug: "chatgpt_alpha_model_external_access_reserved_gate_13", MaxTokens: 262144},
	})
	if !cat.HasLiveSync() {
		t.Fatal("expected HasLiveSync=true after live sync")
	}
	got := cat.List()
	if len(got) != 2 {
		t.Fatalf("expected exactly 2 live models, got %d: %+v", len(got), got)
	}
	if !cat.Has("gpt-6") || !cat.Has("gpt-6-t-mini") {
		t.Fatalf("expected live models present, got %+v", got)
	}
	if cat.Has("gpt-6-mini") || cat.Has("chatgpt_alpha_model_external_access_reserved_gate_13") {
		t.Fatalf("expected stale bundled and internal gate models pruned, got %+v", got)
	}
}