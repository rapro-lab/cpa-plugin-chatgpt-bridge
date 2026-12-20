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

// TranslateOpenAItoAndroid converts an OpenAI Chat Completions request into an Android /conversation payload.
func TranslateOpenAItoAndroid(req OpenAIRequest, cfg Config) (AndroidRequestBody, []tools.Spec) {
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
	if len(sysParts) > 0 {
		sysBlock := strings.Join(sysParts, "\n\n")
		if len(sysBlock) > maxSystemChars {
			sysBlock = trimPrefixBytes(sysBlock, maxSystemChars) + "\n...[truncated]"
		}
		promptSections = append(promptSections, "<system_instructions>\n"+sysBlock+"\n</system_instructions>")
	}
	if len(funcSpecs) > 0 {
		promptSections = append(promptSections, tools.BuildInstructions(funcSpecs, req.ToolChoice))
	}
	if len(transcriptLines) > 0 {
		transcriptBudget := maxTranscriptChars
		if len(promptSections) > 0 {
			used := len(strings.Join(promptSections, "\n\n")) + 2
			if remaining := maxFinalPromptChars - used; remaining < transcriptBudget {
				transcriptBudget = remaining
			}
			if transcriptBudget < 4000 {
				transcriptBudget = 4000
			}
		}
		// If there is only a single user turn and no system/tools, send clean user text directly
		if len(transcriptLines) == 1 && len(promptSections) == 0 && strings.HasPrefix(transcriptLines[0], "[User]: ") {
			single := strings.TrimPrefix(transcriptLines[0], "[User]: ")
			if len(single) > transcriptBudget {
				single = trimPrefixBytes(single, transcriptBudget) + "\n...[truncated]"
			}
			promptSections = append(promptSections, single)
		} else {
			transcript := strings.Join(transcriptLines, "\n\n")
			if len(transcript) > transcriptBudget {
				transcript = "...[earlier turns truncated]\n\n" + trimSuffixBytes(transcript, transcriptBudget)
			}
			promptSections = append(promptSections, transcript)
		}
	}

	finalPrompt := strings.Join(promptSections, "\n\n")
	if strings.TrimSpace(finalPrompt) == "" {
		finalPrompt = "Hello"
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

	return body, funcSpecs
}

// BuildContinuationText builds the delta message text when continuing an existing Android conversation.
func BuildContinuationText(messages []OpenAIMessage, maxChars int, funcSpecs []tools.Spec, toolChoice any) string {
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
	out := strings.Join(parts, "\n\n")
	if len(out) > maxChars {
		out = trimPrefixBytes(out, maxChars) + "\n...[truncated]"
	}
	return out
}
