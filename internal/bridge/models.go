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
	if upstreamMax <= 0 || upstreamMax > SafeSingleTurnInputTokens {
		return SafeSingleTurnInputTokens
	}
	return upstreamMax
}

var bundledModels = []ModelMetadata{
	{ID: "gpt-5-3", DisplayName: "GPT-5.3", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-5", DisplayName: "GPT-5.5", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-mini", DisplayName: "GPT-5 Mini", MaxTokens: 8191, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-3-mini", DisplayName: "GPT-5.3 Mini", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-5-mini", DisplayName: "GPT-5.5 Mini", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-4-t-mini", DisplayName: "GPT-5.4 Thinking Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-5-6", DisplayName: "GPT-5.6", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-6-mini", DisplayName: "GPT-5.6 Mini", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-6-t-mini", DisplayName: "GPT-5.6 Thinking Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-5-6-t-mini-mini", DisplayName: "GPT-5.6 Thinking Mini Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-6", DisplayName: "GPT-6", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-6-mini", DisplayName: "GPT-6 Mini", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-6-t-mini", DisplayName: "GPT-6 Thinking Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "gpt-6-t-mini-mini", DisplayName: "GPT-6 Thinking Mini Mini", MaxTokens: 262144, Source: "bundled", SupportsAnon: false, SupportsReasoning: true},
	{ID: "research", DisplayName: "Deep Research", MaxTokens: 34815, Source: "bundled", SupportsAnon: false},
	{ID: "auto", DisplayName: "ChatGPT Auto", MaxTokens: 34834, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-5-instant", DisplayName: "GPT-5.5 Instant", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-6-instant", DisplayName: "GPT-5.6 Instant", MaxTokens: 52815, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5-5-thinking", DisplayName: "GPT-5.5 Thinking", MaxTokens: 262144, Source: "bundled", SupportsAnon: true, SupportsReasoning: true},
	{ID: "gpt-5-6-thinking", DisplayName: "GPT-5.6 Thinking", MaxTokens: 262144, Source: "bundled", SupportsAnon: true, SupportsReasoning: true},
	{ID: "gpt-5.5-wm", DisplayName: "GPT-5.5 WM", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5.6-sol-wm", DisplayName: "GPT-5.6 Sol WM", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5.6-terra-wm", DisplayName: "GPT-5.6 Terra WM", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "gpt-5.6-luna-wm", DisplayName: "GPT-5.6 Luna WM", MaxTokens: 262144, Source: "bundled", SupportsAnon: true},
	{ID: "o3", DisplayName: "OpenAI o3", MaxTokens: 196608, Source: "bundled", SupportsAnon: true, SupportsReasoning: true},
}

type ModelCatalog struct {
	mu     sync.RWMutex
	models map[string]ModelMetadata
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

func (c *ModelCatalog) UpsertRemote(entries []AndroidModelEntry) (added int, updated int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, entry := range entries {
		slug := strings.TrimSpace(entry.Slug)
		if slug == "" {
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
			c.models[slug] = ModelMetadata{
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
		c.models[slug] = existing
		if changed {
			updated++
		}
	}
	return added, updated
}
