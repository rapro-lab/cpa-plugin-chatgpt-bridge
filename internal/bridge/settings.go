package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	LargePromptModeTruncate   = "truncate"
	LargePromptModeAttachment = "attachment"

	DefaultMaxPromptChars     = 72000
	DefaultMaxSystemChars     = 16000
	DefaultModelContextTokens = SafeSingleTurnInputTokens

	minMaxPromptChars     = 4000
	maxMaxPromptChars     = 2000000
	minMaxSystemChars     = 1000
	maxMaxSystemChars     = 500000
	minModelContextTokens = 2000
	maxModelContextTokens = 1000000
)

// RuntimeSettings controls live prompt/context limits and large-prompt handling.
// Persisted in settings.json inside DataDir so changes take effect immediately
// without restarting or reloading the CPA plugin.
type RuntimeSettings struct {
	MaxPromptChars     int    `json:"max_prompt_chars"`
	MaxSystemChars     int    `json:"max_system_chars"`
	ModelContextTokens int64  `json:"model_context_tokens"`
	LargePromptMode    string `json:"large_prompt_mode"`
}

func DefaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		MaxPromptChars:     DefaultMaxPromptChars,
		MaxSystemChars:     DefaultMaxSystemChars,
		ModelContextTokens: DefaultModelContextTokens,
		LargePromptMode:    LargePromptModeTruncate,
	}
}

func NormalizeRuntimeSettings(s RuntimeSettings) RuntimeSettings {
	def := DefaultRuntimeSettings()

	if s.MaxPromptChars <= 0 {
		s.MaxPromptChars = def.MaxPromptChars
	} else if s.MaxPromptChars < minMaxPromptChars {
		s.MaxPromptChars = minMaxPromptChars
	} else if s.MaxPromptChars > maxMaxPromptChars {
		s.MaxPromptChars = maxMaxPromptChars
	}

	if s.MaxSystemChars <= 0 {
		s.MaxSystemChars = def.MaxSystemChars
	} else if s.MaxSystemChars < minMaxSystemChars {
		s.MaxSystemChars = minMaxSystemChars
	} else if s.MaxSystemChars > maxMaxSystemChars {
		s.MaxSystemChars = maxMaxSystemChars
	}

	if s.ModelContextTokens <= 0 {
		s.ModelContextTokens = def.ModelContextTokens
	} else if s.ModelContextTokens < minModelContextTokens {
		s.ModelContextTokens = minModelContextTokens
	} else if s.ModelContextTokens > maxModelContextTokens {
		s.ModelContextTokens = maxModelContextTokens
	}

	switch strings.ToLower(strings.TrimSpace(s.LargePromptMode)) {
	case LargePromptModeAttachment:
		s.LargePromptMode = LargePromptModeAttachment
	default:
		s.LargePromptMode = LargePromptModeTruncate
	}

	return s
}

// SettingsStore provides thread-safe, disk-persisted RuntimeSettings.
type SettingsStore struct {
	mu       sync.RWMutex
	path     string
	settings RuntimeSettings
}

func NewSettingsStore(dataDir string) *SettingsStore {
	st := &SettingsStore{
		settings: DefaultRuntimeSettings(),
	}
	if strings.TrimSpace(dataDir) != "" {
		st.path = filepath.Join(dataDir, "settings.json")
		st.load()
	}
	return st
}

func (s *SettingsStore) Get() RuntimeSettings {
	if s == nil {
		return DefaultRuntimeSettings()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *SettingsStore) Update(next RuntimeSettings) RuntimeSettings {
	norm := NormalizeRuntimeSettings(next)
	if s == nil {
		return norm
	}
	s.mu.Lock()
	s.settings = norm
	s.saveLocked()
	s.mu.Unlock()
	return norm
}

func (s *SettingsStore) Reset() RuntimeSettings {
	return s.Update(DefaultRuntimeSettings())
}

func (s *SettingsStore) load() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var loaded RuntimeSettings
	if err := json.Unmarshal(raw, &loaded); err == nil {
		s.settings = NormalizeRuntimeSettings(loaded)
	}
}

func (s *SettingsStore) saveLocked() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	raw, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}
