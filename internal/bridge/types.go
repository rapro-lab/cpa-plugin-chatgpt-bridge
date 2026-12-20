package bridge

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"time"
)

const (
	DefaultAuthBaseURL = "https://android.chat.openai.com/backend-api"
	DefaultAnonBaseURL = "https://android.chat.openai.com/backend-anon"
	DefaultModel       = "gpt-5-3"
	DefaultUserAgent   = "ChatGPT/1.2026.174 (Android 14; Android)"

	// SafeSingleTurnInputTokens is the empirically verified safe single-turn input
	// ceiling (~80k chars) before ChatGPT Android's /backend-api/conversation
	// endpoint rejects messages with 502/413 ("message_length_exceeds_limit").
	SafeSingleTurnInputTokens       int64 = 20000
	DefaultToolContinuationMaxChars       = 72000
)

// Config controls the ChatGPT Android bridge runtime behavior.
type Config struct {
	BaseURL                  string
	AnonBaseURL              string
	OAIDeviceID              string
	ProxyURL                 string
	DataDir                  string
	UpstreamTimeout          time.Duration
	AnonFallback             bool
	ToolContinuationMaxChars int
	TimezoneOffsetMin        int
}

func DefaultConfig(dataDir string) Config {
	return Config{
		BaseURL:                  DefaultAuthBaseURL,
		AnonBaseURL:              DefaultAnonBaseURL,
		OAIDeviceID:              NewUUID(),
		DataDir:                  dataDir,
		UpstreamTimeout:          90 * time.Second,
		AnonFallback:             true,
		ToolContinuationMaxChars: DefaultToolContinuationMaxChars,
		TimezoneOffsetMin:        -180,
	}
}

// NewUUID generates a random RFC 4122 version 4 UUID using crypto/rand.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// OpenAI Chat Completions types

type OpenAIRequest struct {
	Model          string           `json:"model"`
	Messages       []OpenAIMessage  `json:"messages"`
	Stream         *bool            `json:"stream,omitempty"`
	StreamOptions  *StreamOptions   `json:"stream_options,omitempty"`
	Tools          []ToolDefinition `json:"tools,omitempty"`
	ToolChoice     any              `json:"tool_choice,omitempty"`
	User           string           `json:"user,omitempty"`
	Temperature    *float64         `json:"temperature,omitempty"`
	MaxTokens      *int             `json:"max_tokens,omitempty"`
	MaxCompTokens  *int             `json:"max_completion_tokens,omitempty"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
}

type StreamOptions struct {
	IncludeUsage *bool `json:"include_usage,omitempty"`
}

type OpenAIMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	Name       string          `json:"name,omitempty"`
	ToolCalls  []ToolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type ToolDefinition struct {
	Type     string            `json:"type"`
	Function *FunctionToolSpec `json:"function,omitempty"`
}

type FunctionToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type ToolCall struct {
	Index    *int             `json:"index,omitempty"`
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type OpenAIChatResponse struct {
	ID                string         `json:"id"`
	Object            string         `json:"object"`
	Created           int64          `json:"created"`
	Model             string         `json:"model"`
	Choices           []OpenAIChoice `json:"choices"`
	Usage             *Usage         `json:"usage,omitempty"`
	SystemFingerprint string         `json:"system_fingerprint,omitempty"`
}

type OpenAIChoice struct {
	Index        int               `json:"index"`
	Message      OpenAIRespMessage `json:"message"`
	FinishReason string            `json:"finish_reason"`
}

type OpenAIRespMessage struct {
	Role      string     `json:"role"`
	Content   *string    `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

type OpenAIChunk struct {
	ID                string              `json:"id"`
	Object            string              `json:"object"`
	Created           int64               `json:"created"`
	Model             string              `json:"model"`
	Choices           []OpenAIChunkChoice `json:"choices"`
	Usage             *Usage              `json:"usage,omitempty"`
	SystemFingerprint string              `json:"system_fingerprint,omitempty"`
}

type OpenAIChunkChoice struct {
	Index        int              `json:"index"`
	Delta        OpenAIChunkDelta `json:"delta"`
	FinishReason *string          `json:"finish_reason"`
}

type OpenAIChunkDelta struct {
	Role      string     `json:"role,omitempty"`
	Content   string     `json:"content,omitempty"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

// Android ChatGPT API types

type AndroidAttachment struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Size          int    `json:"size"`
	MimeType      string `json:"mime_type"`
	FileTokenSize int    `json:"file_token_size,omitempty"`
}

type AndroidMessageMetadata struct {
	Attachments []AndroidAttachment `json:"attachments,omitempty"`
}

type AndroidMessage struct {
	ID       string                  `json:"id"`
	Author   AndroidAuthor           `json:"author"`
	Content  AndroidContent          `json:"content"`
	Metadata *AndroidMessageMetadata `json:"metadata,omitempty"`
}

type AndroidAuthor struct {
	Role string `json:"role"`
}

type AndroidContent struct {
	ContentType string   `json:"content_type"`
	Parts       []string `json:"parts"`
}

type AndroidConversationMode struct {
	Kind string `json:"kind"`
}

// AndroidRequestBody matches android.chat.openai.com/backend-api/conversation.
// Note: forceUseSse MUST NOT be present (upstream rejects it with 422).
type AndroidRequestBody struct {
	Action                     string                  `json:"action"`
	Messages                   []AndroidMessage        `json:"messages"`
	Model                      string                  `json:"model"`
	ParentMessageID            string                  `json:"parent_message_id"`
	ConversationID             *string                 `json:"conversation_id"`
	TimezoneOffsetMin          int                     `json:"timezone_offset_min"`
	Suggestions                []string                `json:"suggestions"`
	HistoryAndTrainingDisabled bool                    `json:"history_and_training_disabled"`
	ConversationMode           AndroidConversationMode `json:"conversation_mode"`
	ForceParagen               bool                    `json:"force_paragen"`
	ForceParagenModelSlug      string                  `json:"force_paragen_model_slug"`
	ForceNulligen              bool                    `json:"force_nulligen"`
	ForceRateLimit             bool                    `json:"force_rate_limit"`
	ForceUseSearch             bool                    `json:"forceUseSearch"`
}

type AndroidSSEEvent struct {
	ConversationID string             `json:"conversation_id,omitempty"`
	Error          any                `json:"error,omitempty"`
	Message        *AndroidSSEMessage `json:"message,omitempty"`
	Type           string             `json:"type,omitempty"`
}

type AndroidSSEMessage struct {
	ID       string             `json:"id,omitempty"`
	Status   string             `json:"status,omitempty"`
	EndTurn  *bool              `json:"end_turn,omitempty"`
	Author   *AndroidAuthor     `json:"author,omitempty"`
	Content  *AndroidSSEContent `json:"content,omitempty"`
	Metadata map[string]any     `json:"metadata,omitempty"`
}

type AndroidSSEContent struct {
	ContentType string            `json:"content_type,omitempty"`
	Parts       []json.RawMessage `json:"parts,omitempty"`
}

type AndroidConversation struct {
	ConversationID string                             `json:"conversation_id,omitempty"`
	CurrentNode    string                             `json:"current_node,omitempty"`
	Mapping        map[string]AndroidConversationNode `json:"mapping,omitempty"`
}

type AndroidConversationNode struct {
	ID       string             `json:"id,omitempty"`
	Parent   *string            `json:"parent,omitempty"`
	Children []string           `json:"children,omitempty"`
	Message  *AndroidSSEMessage `json:"message,omitempty"`
}
