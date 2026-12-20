package bridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge/tools"
)

const (
	maxSystemChars      = 16000
	maxTranscriptChars  = 72000
	maxFinalPromptChars = 72000
)

func trimPrefixBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

func trimSuffixBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// NormalizeContent extracts plain text from an OpenAI message content field (string or array of parts).
func NormalizeContent(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []map[string]any
	if err := json.Unmarshal(raw, &parts); err == nil {
		var out []string
		for _, p := range parts {
			if t, _ := p["type"].(string); t == "text" || t == "input_text" || t == "output_text" {
				if txt, _ := p["text"].(string); txt != "" {
					out = append(out, txt)
				}
			}
		}
		return strings.Join(out, "\n")
	}
	return trimmed
}

// ParseConversationID splits "convId:parentId" from OpenAI's user field.
func ParseConversationID(user string) (convID string, parentID string) {
	user = strings.TrimSpace(user)
	if user == "" {
		return "", ""
	}
	parts := strings.SplitN(user, ":", 2)
	if len(parts) == 2 && len(parts[0]) >= 8 {
		return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	}
	return "", ""
}

// ExtractFunctionTools converts OpenAI tool definitions into normalized function tool specs and detects web_search.
func ExtractFunctionTools(defs []ToolDefinition) (specs []tools.Spec, hasWebSearch bool) {
	for _, d := range defs {
		switch strings.ToLower(strings.TrimSpace(d.Type)) {
		case "web_search", "web_search_preview":
			hasWebSearch = true
		case "function":
			if d.Function != nil && strings.TrimSpace(d.Function.Name) != "" {
				name := strings.TrimSpace(d.Function.Name)
				if name == "web_search" {
					hasWebSearch = true
				}
				specs = append(specs, tools.Spec{
					Name:        name,
					Description: d.Function.Description,
					Parameters:  d.Function.Parameters,
				})
			}
		}
	}
	return specs, hasWebSearch
}

// TranslationResult holds the translated Android request along with the
// untruncated prompt so attachment mode can upload full context when needed.
type TranslationResult struct {
	Body       AndroidRequestBody
	FuncSpecs  []tools.Spec
	FullPrompt string
	Truncated  bool
}

// BuildAttachmentWrapperPrompt builds a concise prompt instructing the model
// to read the full attached context file.
func BuildAttachmentWrapperPrompt(filename string, isContinuation bool) string {
	if isContinuation {
		return fmt.Sprintf("The full continuation input and tool results are in the attached file (%s). Read the entire attached file carefully and continue responding.", filename)
	}
	return fmt.Sprintf("The full instructions, context, and conversation are in the attached file (%s). Read the entire attached file carefully, follow all system and tool instructions inside it, and respond directly to the latest request.", filename)
}

// TranslateOpenAItoAndroid converts an OpenAI Chat Completions request into an Android /conversation payload
// using default prompt/system limits.
func TranslateOpenAItoAndroid(req OpenAIRequest, cfg Config) (AndroidRequestBody, []tools.Spec) {
	res := TranslateOpenAItoAndroidWithSettings(req, cfg, DefaultRuntimeSettings())
	return res.Body, res.FuncSpecs
}

// TranslateOpenAItoAndroidWithSettings converts an OpenAI Chat Completions request into an Android /conversation
// payload honoring live RuntimeSettings limits while also returning the full untruncated prompt.
func TranslateOpenAItoAndroidWithSettings(req OpenAIRequest, cfg Config, settings RuntimeSettings) TranslationResult {
	settings = NormalizeRuntimeSettings(settings)
	maxSys := settings.MaxSystemChars
	maxPrompt := settings.MaxPromptChars

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = DefaultModel
	}

	funcSpecs, hasWebSearch := ExtractFunctionTools(req.Tools)
	if tcStr, ok := req.ToolChoice.(string); ok && strings.EqualFold(strings.TrimSpace(tcStr), "none") {
		funcSpecs = nil
	} else if forced := tools.ForcedToolName(req.ToolChoice); forced != "" {
		filtered := make([]tools.Spec, 0, 1)
		for _, s := range funcSpecs {
			if s.Name == forced {
				filtered = append(filtered, s)
			}
		}
		funcSpecs = filtered
	}

	var sysParts []string
	var transcriptLines []string

	for _, msg := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		text := strings.TrimSpace(NormalizeContent(msg.Content))
		switch role {
		case "system", "developer":
			if text != "" {
				sysParts = append(sysParts, text)
			}
		case "user":
			if text != "" {
				transcriptLines = append(transcriptLines, "[User]: "+text)
			}
		case "assistant":
			if len(msg.ToolCalls) > 0 {
				var callSnippets []string
				for _, tc := range msg.ToolCalls {
					callSnippets = append(callSnippets, fmt.Sprintf("<tool_call>{\"name\":%q,\"arguments\":%s}</tool_call>", tc.Function.Name, tc.Function.Arguments))
				}
				joined := strings.Join(callSnippets, "\n")
				if text != "" {
					transcriptLines = append(transcriptLines, "[Assistant]: "+text+"\n"+joined)
				} else {
					transcriptLines = append(transcriptLines, "[Assistant]: "+joined)
				}
			} else if text != "" {
				transcriptLines = append(transcriptLines, "[Assistant]: "+text)
			}
		case "tool":
			idLabel := msg.ToolCallID
			if idLabel == "" {
				idLabel = msg.Name
			}
			transcriptLines = append(transcriptLines, fmt.Sprintf("[Tool Result (%s)]: %s", idLabel, text))
		}
	}

	var promptSections []string
	var fullSections []string
	truncated := false

	if len(sysParts) > 0 {
		rawSys := strings.Join(sysParts, "\n\n")
		fullSections = append(fullSections, "<system_instructions>\n"+rawSys+"\n</system_instructions>")
		sysBlock := rawSys
		if len(sysBlock) > maxSys {
			sysBlock = trimPrefixBytes(sysBlock, maxSys) + "\n...[truncated]"
			truncated = true
		}
		promptSections = append(promptSections, "<system_instructions>\n"+sysBlock+"\n</system_instructions>")
	}
	if len(funcSpecs) > 0 {
		toolInstr := tools.BuildInstructions(funcSpecs, req.ToolChoice)
		promptSections = append(promptSections, toolInstr)
		fullSections = append(fullSections, toolInstr)
	}
	if len(transcriptLines) > 0 {
		transcriptBudget := maxPrompt
		if len(promptSections) > 0 {
			used := len(strings.Join(promptSections, "\n\n")) + 2
			if remaining := maxPrompt - used; remaining < transcriptBudget {
				transcriptBudget = remaining
			}
			if transcriptBudget < 4000 {
				transcriptBudget = 4000
			}
		}
		// If there is only a single user turn and no system/tools, send clean user text directly
		if len(transcriptLines) == 1 && len(promptSections) == 0 && strings.HasPrefix(transcriptLines[0], "[User]: ") {
			singleFull := strings.TrimPrefix(transcriptLines[0], "[User]: ")
			fullSections = append(fullSections, singleFull)
			single := singleFull
			if len(single) > transcriptBudget {
				single = trimPrefixBytes(single, transcriptBudget) + "\n...[truncated]"
				truncated = true
			}
			promptSections = append(promptSections, single)
		} else {
			transcriptFull := strings.Join(transcriptLines, "\n\n")
			fullSections = append(fullSections, transcriptFull)
			transcript := transcriptFull
			if len(transcript) > transcriptBudget {
				transcript = "...[earlier turns truncated]\n\n" + trimSuffixBytes(transcript, transcriptBudget)
				truncated = true
			}
			promptSections = append(promptSections, transcript)
		}
	}

	finalPrompt := strings.Join(promptSections, "\n\n")
	if strings.TrimSpace(finalPrompt) == "" {
		finalPrompt = "Hello"
	}
	fullPrompt := strings.Join(fullSections, "\n\n")
	if strings.TrimSpace(fullPrompt) == "" {
		fullPrompt = "Hello"
	}
	if len(fullPrompt) > maxPrompt {
		truncated = true
	}

	tz := cfg.TimezoneOffsetMin
	if tz == 0 {
		tz = -180
	}

	body := AndroidRequestBody{
		Action: "next",
		Messages: []AndroidMessage{
			{
				ID:     NewUUID(),
				Author: AndroidAuthor{Role: "user"},
				Content: AndroidContent{
					ContentType: "text",
					Parts:       []string{finalPrompt},
				},
			},
		},
		Model:                      model,
		ParentMessageID:            NewUUID(),
		ConversationID:             nil, // MUST serialize as null for new conversations
		TimezoneOffsetMin:          tz,
		Suggestions:                []string{},
		HistoryAndTrainingDisabled: false,
		ConversationMode:           AndroidConversationMode{Kind: "primary_assistant"},
		ForceParagen:               false,
		ForceParagenModelSlug:      "",
		ForceNulligen:              false,
		ForceRateLimit:             false,
		ForceUseSearch:             hasWebSearch,
	}

	return TranslationResult{
		Body:       body,
		FuncSpecs:  funcSpecs,
		FullPrompt: fullPrompt,
		Truncated:  truncated,
	}
}

// BuildContinuationText builds the delta message text when continuing an existing Android conversation.
func BuildContinuationText(messages []OpenAIMessage, maxChars int, funcSpecs []tools.Spec, toolChoice any) string {
	out, _, _ := BuildContinuationTextWithFull(messages, maxChars, funcSpecs, toolChoice)
	return out
}

// BuildContinuationTextWithFull builds both the safe truncated continuation text and the full untruncated text.
func BuildContinuationTextWithFull(messages []OpenAIMessage, maxChars int, funcSpecs []tools.Spec, toolChoice any) (truncated string, full string, wasTruncated bool) {
	if maxChars <= 0 {
		maxChars = DefaultToolContinuationMaxChars
	}
	// Gather trailing tool results or the last user message
	var parts []string
	i := len(messages) - 1
	for i >= 0 && strings.EqualFold(messages[i].Role, "tool") {
		txt := strings.TrimSpace(NormalizeContent(messages[i].Content))
		idLabel := messages[i].ToolCallID
		if idLabel == "" {
			idLabel = messages[i].Name
		}
		parts = append([]string{fmt.Sprintf("[Tool Result (%s)]: %s", idLabel, txt)}, parts...)
		i--
	}
	if len(parts) == 0 && len(messages) > 0 {
		last := messages[len(messages)-1]
		txt := strings.TrimSpace(NormalizeContent(last.Content))
		if txt != "" {
			parts = append(parts, txt)
		}
	}
	if len(funcSpecs) > 0 {
		if dir := tools.ToolChoiceDirective(toolChoice); dir != "" {
			parts = append(parts, dir)
		}
	}
	full = strings.Join(parts, "\n\n")
	truncated = full
	if len(truncated) > maxChars {
		truncated = trimPrefixBytes(truncated, maxChars) + "\n...[truncated]"
		wasTruncated = true
	}
	return truncated, full, wasTruncated
}
