package bridge

import (
	"sort"
	"strings"
	"sync"
	"time"
)

type ModelMetadata struct {
	ID                  string
	DisplayName         string
	Description         string
	MaxTokens           int64
	Source              string
	ObservedAt          string
	SupportsAnon        bool
	SupportsReasoning   bool
}

type AndroidModelEntry struct {
	Slug        string `json:"slug"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MaxTokens   int64  `json:"max_tokens,omitempty"`
}

// EffectiveInputTokenLimit clamps the upstream model's advertised context window
// to the empirically verified safe single-turn ceiling for ChatGPT Android's
// /backend-api/conversation endpoint.
func EffectiveInputTokenLimit(upstreamMax int64) int64 {
	return EffectiveInputTokenLimitWithCap(upstreamMax, SafeSingleTurnInputTokens)
}

// EffectiveInputTokenLimitWithCap clamps upstreamMax to capTokens (defaulting to
// SafeSingleTurnInputTokens when capTokens <= 0).
func EffectiveInputTokenLimitWithCap(upstreamMax, capTokens int64) int64 {
	if capTokens <= 0 {
		capTokens = SafeSingleTurnInputTokens
	}
	if upstreamMax <= 0 || upstreamMax > capTokens {
		return capTokens
	}
	return upstreamMax
}

var bundledModels = []ModelMetadata{
	{ID: "auto", DisplayName: "ChatGPT Auto", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-6-mini", DisplayName: "GPT-5.6 Mini", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-6-t-mini", DisplayName: "GPT-5.6 Thinking Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-5-6-t-mini-mini", DisplayName: "GPT-5.6 Thinking Mini Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-5.6-luna-wm", DisplayName: "GPT-5.6 Luna", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5.6-terra-wm", DisplayName: "GPT-5.6 Terra", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-6", DisplayName: "GPT-6", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-6-mini", DisplayName: "GPT-6 Mini", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-6-t-mini", DisplayName: "GPT-6 Thinking Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-6-t-mini-mini", DisplayName: "GPT-6 Thinking Mini Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "research", DisplayName: "Deep Research", MaxTokens: 34815, Source: "bundled", SupportsAnon: false},
}

func isInternalModelSlug(slug string) bool {
	lower := strings.ToLower(strings.TrimSpace(slug))
	return strings.HasPrefix(lower, "chatgpt_alpha_model_external_access_reserved_gate")
}

type ModelCatalog struct {
	mu          sync.RWMutex
	models      map[string]ModelMetadata
	hasLiveSync bool
}

func NewModelCatalog() *ModelCatalog {
	c := &ModelCatalog{
		models: make(map[string]ModelMetadata, len(bundledModels)),
	}
	for _, m := range bundledModels {
		c.models[m.ID] = m
	}
	return c
}

func (c *ModelCatalog) HasLiveSync() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hasLiveSync
}

func (c *ModelCatalog) Get(id string) (ModelMetadata, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m, ok := c.models[strings.TrimSpace(id)]
	return m, ok
}

func (c *ModelCatalog) Has(id string) bool {
	_, ok := c.Get(id)
	return ok
}

func (c *ModelCatalog) List() []ModelMetadata {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]ModelMetadata, 0, len(c.models))
	for _, m := range c.models {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

// UpsertRemote replaces the active catalog with the live models returned by
// ChatGPT's /backend-api/models endpoint (filtering out internal alpha gates).
// If entries contains no usable slugs, the existing catalog is preserved.
func (c *ModelCatalog) UpsertRemote(entries []AndroidModelEntry) (added int, updated int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	next := make(map[string]ModelMetadata, len(entries))

	for _, entry := range entries {
		slug := strings.TrimSpace(entry.Slug)
		if slug == "" || isInternalModelSlug(slug) {
			continue
		}
		existing, exists := c.models[slug]
		if !exists {
			display := strings.TrimSpace(entry.Title)
			if display == "" {
				display = slug
			}
			maxTok := entry.MaxTokens
			if maxTok <= 0 {
				maxTok = 52815
			}
			next[slug] = ModelMetadata{
				ID:                slug,
				DisplayName:       display,
				Description:       strings.TrimSpace(entry.Description),
				MaxTokens:         maxTok,
				Source:            "live",
				ObservedAt:        now,
				SupportsAnon:      slug != "gpt-5-4-t-mini" && slug != "research",
				SupportsReasoning: strings.Contains(strings.ToLower(slug), "thinking") || strings.Contains(strings.ToLower(slug), "-t-mini") || slug == "o3",
			}
			added++
			continue
		}
		changed := false
		if entry.MaxTokens > 0 && entry.MaxTokens != existing.MaxTokens {
			existing.MaxTokens = entry.MaxTokens
			changed = true
		}
		if title := strings.TrimSpace(entry.Title); title != "" && title != existing.DisplayName {
			existing.DisplayName = title
			changed = true
		}
		if desc := strings.TrimSpace(entry.Description); desc != "" && desc != existing.Description {
			existing.Description = desc
			changed = true
		}
		existing.Source = "live"
		existing.ObservedAt = now
		next[slug] = existing
		if changed {
			updated++
		}
	}

	if len(next) == 0 {
		return 0, 0
	}
	c.models = next
	c.hasLiveSync = true
	return added, updated
}
