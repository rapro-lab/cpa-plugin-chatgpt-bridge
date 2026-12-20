package bridge

import "math"

// EstimateTokens provides a fast character-based token estimate (~4 chars/token).
func EstimateTokens(text string) int {
	if len(text) == 0 {
		return 0
	}
	return int(math.Ceil(float64(len(text)) / 4.0))
}

func BuildUsage(promptText, completionText string) Usage {
	pt := EstimateTokens(promptText)
	ct := EstimateTokens(completionText)
	return Usage{
		PromptTokens:     pt,
		CompletionTokens: ct,
		TotalTokens:      pt + ct,
	}
}
