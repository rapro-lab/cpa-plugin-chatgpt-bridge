package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	MaxToolLoopSteps = 32
	MaxBatchCalls    = 8
)

// Spec is a normalized function tool specification.
type Spec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ParsedCall represents one parsed <tool_call> invocation.
type ParsedCall struct {
	ID        string
	Name      string
	Arguments string
}

// ValidationError describes a schema or protocol error on a tool call.
type ValidationError struct {
	Path    string
	Keyword string
	Message string
}

// Ledger summarizes tool-call turns in a message history.
type Ledger struct {
	Phase        string // "initial", "tool_result", "followup"
	StepCount    int
	LastCallIDs  []string
	ErrorMessage string
}

// StableSignature produces a deterministic SHA-256 fingerprint of a tool catalog.
func StableSignature(specs []Spec) string {
	if len(specs) == 0 {
		return ""
	}
	sorted := make([]Spec, len(specs))
	copy(sorted, specs)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	raw, _ := json.Marshal(sorted)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// BuildInstructions builds the <tool_system> prompt block injected for Android API tool use.
func BuildInstructions(specs []Spec, toolChoice any) string {
	if len(specs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<tool_system>\n")
	b.WriteString("You have access to the following external tools. When you need to invoke a tool, emit one or more XML tags using the EXACT format below and NOTHING else outside the tags when calling tools:\n")
	b.WriteString("<tool_call>{\"name\":\"tool_name\",\"arguments\":{...}}</tool_call>\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Use ONLY declared tool names and valid JSON object arguments matching the schema.\n")
	b.WriteString("- Do not wrap <tool_call> inside markdown code fences.\n")
	b.WriteString("- If you do not need a tool, respond normally in plain text without <tool_call> tags.\n\n")
	b.WriteString("Available tools:\n")
	for _, s := range specs {
		compact := map[string]any{"name": s.Name}
		if d := strings.TrimSpace(s.Description); d != "" {
			if len(d) > 220 {
				d = d[:220] + "..."
			}
			compact["description"] = d
		}
		if len(s.Parameters) > 0 {
			compact["parameters"] = s.Parameters
		}
		line, _ := json.Marshal(compact)
		b.WriteString("- ")
		b.Write(line)
		b.WriteByte('\n')
	}
	if directive := ToolChoiceDirective(toolChoice); directive != "" {
		b.WriteByte('\n')
		b.WriteString(directive)
		b.WriteByte('\n')
	}
	b.WriteString("</tool_system>")
	return b.String()
}

// ToolChoiceDirective formats an OpenAI tool_choice value into an explicit instruction.
func ToolChoiceDirective(choice any) string {
	if choice == nil {
		return ""
	}
	switch v := choice.(type) {
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "required":
			return "IMPORTANT: You MUST call at least one available tool using <tool_call>...</tool_call> in this turn."
		case "none":
			return "IMPORTANT: Do NOT call any tools in this turn. Answer directly."
		}
	case map[string]any:
		if fn, ok := v["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok && strings.TrimSpace(name) != "" {
				return fmt.Sprintf("IMPORTANT: You MUST call the function %q using <tool_call>...</tool_call> in this turn.", strings.TrimSpace(name))
			}
		}
	}
	return ""
}

// ForcedToolName extracts the forced function name from tool_choice, if any.
func ForcedToolName(choice any) string {
	m, ok := choice.(map[string]any)
	if !ok {
		return ""
	}
	fn, ok := m["function"].(map[string]any)
	if !ok {
		return ""
	}
	name, _ := fn["name"].(string)
	return strings.TrimSpace(name)
}

// ParseToolCalls extracts <tool_call>...</tool_call> blocks outside markdown code fences.
func ParseToolCalls(text string, idGen func() string) []ParsedCall {
	const openTag = "<tool_call>"
	const closeTag = "</tool_call>"

	var calls []ParsedCall
	inFence := false
	i := 0
	n := len(text)

	for i < n {
		// Detect triple backtick code fences at start of line or anywhere
		if strings.HasPrefix(text[i:], "```") {
			inFence = !inFence
			i += 3
			continue
		}
		if !inFence && strings.HasPrefix(text[i:], openTag) {
			start := i + len(openTag)
			endRel := strings.Index(text[start:], closeTag)
			if endRel < 0 {
				break
			}
			inner := strings.TrimSpace(text[start : start+endRel])
			if call, ok := decodeToolCallPayload(inner, idGen); ok {
				calls = append(calls, call)
			}
			i = start + endRel + len(closeTag)
			continue
		}
		i++
	}
	return calls
}

// ParseBareToolCall parses a response that is purely a bare JSON {"name":...,"arguments":{...}}.
func ParseBareToolCall(text string, idGen func() string) []ParsedCall {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") || strings.Contains(trimmed, "```") {
		return nil
	}
	if call, ok := decodeToolCallPayload(trimmed, idGen); ok {
		return []ParsedCall{call}
	}
	return nil
}

func decodeToolCallPayload(raw string, idGen func() string) (ParsedCall, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ParsedCall{}, false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		// Lightweight repair for trailing commas before } or ]
		repaired := strings.ReplaceAll(raw, ",}", "}")
		repaired = strings.ReplaceAll(repaired, ",]", "]")
		if err2 := json.Unmarshal([]byte(repaired), &obj); err2 != nil {
			return ParsedCall{}, false
		}
	}
	name, _ := obj["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return ParsedCall{}, false
	}
	argsRaw := "{}"
	if rawArgs, exists := obj["arguments"]; exists && rawArgs != nil {
		switch v := rawArgs.(type) {
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				argsRaw = trimmed
			}
		default:
			if b, err := json.Marshal(v); err == nil {
				argsRaw = string(b)
			}
		}
	}
	id := "call_" + strings.ReplaceAll(idGen(), "-", "")[:24]
	return ParsedCall{
		ID:        id,
		Name:      name,
		Arguments: argsRaw,
	}, true
}

// StripToolCallMarkup removes <tool_call>...</tool_call> blocks outside code fences.
func StripToolCallMarkup(text string) string {
	const openTag = "<tool_call>"
	const closeTag = "</tool_call>"
	var b strings.Builder
	inFence := false
	i := 0
	n := len(text)
	for i < n {
		if strings.HasPrefix(text[i:], "```") {
			inFence = !inFence
			b.WriteString("```")
			i += 3
			continue
		}
		if !inFence && strings.HasPrefix(text[i:], openTag) {
			start := i + len(openTag)
			endRel := strings.Index(text[start:], closeTag)
			if endRel >= 0 {
				i = start + endRel + len(closeTag)
				continue
			}
		}
		b.WriteByte(text[i])
		i++
	}
	return strings.TrimSpace(b.String())
}

// ValidateBatch validates parsed tool calls against declared specs and required tool name.
func ValidateBatch(candidates []ParsedCall, specs []Spec, requiredName string) ([]ParsedCall, []ValidationError) {
	if len(candidates) == 0 {
		return nil, nil
	}
	if len(candidates) > MaxBatchCalls {
		return nil, []ValidationError{{
			Path:    "",
			Keyword: "maxToolCalls",
			Message: fmt.Sprintf("a batch may contain at most %d tool calls", MaxBatchCalls),
		}}
	}
	specByName := make(map[string]Spec, len(specs))
	for _, s := range specs {
		specByName[s.Name] = s
	}

	var errs []ValidationError
	seen := make(map[string]struct{}, len(candidates))
	for idx, call := range candidates {
		prefix := fmt.Sprintf("/calls/%d", idx)
		spec, ok := specByName[call.Name]
		if !ok {
			errs = append(errs, ValidationError{
				Path:    prefix + "/name",
				Keyword: "toolName",
				Message: fmt.Sprintf("unknown function %q", call.Name),
			})
			continue
		}
		if requiredName != "" && requiredName != "*" && call.Name != requiredName {
			errs = append(errs, ValidationError{
				Path:    prefix + "/name",
				Keyword: "toolChoice",
				Message: fmt.Sprintf("function must be %q", requiredName),
			})
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil || args == nil {
			errs = append(errs, ValidationError{
				Path:    prefix + "/arguments",
				Keyword: "json",
				Message: "arguments must be a valid JSON object",
			})
			continue
		}
		canonical, _ := json.Marshal(args)
		sig := call.Name + ":" + string(canonical)
		if _, dup := seen[sig]; dup {
			errs = append(errs, ValidationError{
				Path:    prefix,
				Keyword: "duplicateCall",
				Message: "duplicate call in the same batch",
			})
		}
		seen[sig] = struct{}{}

		// Validate required keys if declared in parameters schema
		if reqRaw, ok := spec.Parameters["required"]; ok {
			if reqList, ok := reqRaw.([]any); ok {
				for _, item := range reqList {
					if key, ok := item.(string); ok {
						if _, present := args[key]; !present {
							errs = append(errs, ValidationError{
								Path:    prefix + "/arguments/" + key,
								Keyword: "required",
								Message: fmt.Sprintf("missing required property %q", key),
							})
						}
					}
				}
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return candidates, nil
}
