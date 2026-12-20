package cpa

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

const (
	PluginID           = "chatgpt-bridge"
	ProviderID         = "chatgpt-bridge"
	PluginVersion      = "0.1.0"
	DefaultModelPrefix = "chatgpt-bridge/"
)

// PluginConfig holds plugin-owned configuration loaded from CPA's plugins.configs.chatgpt-bridge.
type PluginConfig struct {
	DataDir               string `json:"data_dir"`
	ModelPrefix           string `json:"model_prefix"`
	RouteUnprefixedModels *bool  `json:"route_unprefixed_models"`
	AnonFallback          *bool  `json:"anon_fallback"`
	BaseURL               string `json:"base_url"`
	AnonBaseURL           string `json:"anon_base_url"`
	ProxyURL              string `json:"proxy_url"`
	OAIDeviceID           string `json:"oai_device_id"`
	UpstreamTimeoutSec    int    `json:"upstream_timeout_sec"`
	TimezoneOffsetMin     int    `json:"timezone_offset_min"`
}

func DefaultPluginConfig() PluginConfig {
	t := true
	return PluginConfig{
		ModelPrefix:           DefaultModelPrefix,
		RouteUnprefixedModels: &t,
		AnonFallback:          &t,
		BaseURL:               bridge.DefaultAuthBaseURL,
		AnonBaseURL:           bridge.DefaultAnonBaseURL,
		UpstreamTimeoutSec:    90,
		TimezoneOffsetMin:     -180,
	}
}

func boolOrDefault(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}

func ConfigFieldsMetadata() []pluginapi.ConfigField {
	return []pluginapi.ConfigField{
		{
			Name:        "model_prefix",
			Type:        pluginapi.ConfigFieldTypeString,
			Default:     DefaultModelPrefix,
			Description: "Optional model prefix routed to ChatGPT Bridge (e.g. chatgpt-bridge/gpt-5-3).",
		},
		{
			Name:        "route_unprefixed_models",
			Type:        pluginapi.ConfigFieldTypeBoolean,
			Default:     true,
			Description: "Route unprefixed ChatGPT Android model slugs (e.g. gpt-5-3, gpt-5-5-thinking) to this plugin.",
		},
		{
			Name:        "anon_fallback",
			Type:        pluginapi.ConfigFieldTypeBoolean,
			Default:     true,
			Description: "Fall back to ChatGPT Android backend-anon when no synced account token is ready.",
		},
		{
			Name:        "proxy_url",
			Type:        pluginapi.ConfigFieldTypeString,
			Default:     "",
			Description: "Optional upstream HTTP/SOCKS5 proxy URL for Android API requests.",
		},
		{
			Name:        "upstream_timeout_sec",
			Type:        pluginapi.ConfigFieldTypeInteger,
			Default:     90,
			Description: "Upstream request timeout in seconds.",
		},
		{
			Name:        "data_dir",
			Type:        pluginapi.ConfigFieldTypeString,
			Default:     "",
			Description: "Optional directory for persisted accounts and sessions (defaults to ~/.cli-proxy-api/chatgpt-bridge).",
		},
	}
}

func ResolveDataDir(configured string) string {
	if dir := strings.TrimSpace(configured); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cli-proxy-api", PluginID)
	}
	return filepath.Join(".", ".chatgpt-bridge-data")
}

// ParsePluginConfig parses CPA's config_yaml (YAML or JSON) without external dependencies.
func ParsePluginConfig(raw []byte) (PluginConfig, bridge.Config, string) {
	pcfg := DefaultPluginConfig()
	trimmed := strings.TrimSpace(string(raw))
	if trimmed != "" {
		if strings.HasPrefix(trimmed, "{") {
			_ = json.Unmarshal([]byte(trimmed), &pcfg)
		} else {
			parseFlatYAML(trimmed, &pcfg)
		}
	}

	dataDir := ResolveDataDir(pcfg.DataDir)
	_ = os.MkdirAll(dataDir, 0o755)

	bcfg := bridge.DefaultConfig(dataDir)
	if strings.TrimSpace(pcfg.BaseURL) != "" {
		bcfg.BaseURL = strings.TrimSpace(pcfg.BaseURL)
	}
	if strings.TrimSpace(pcfg.AnonBaseURL) != "" {
		bcfg.AnonBaseURL = strings.TrimSpace(pcfg.AnonBaseURL)
	}
	if strings.TrimSpace(pcfg.ProxyURL) != "" {
		bcfg.ProxyURL = strings.TrimSpace(pcfg.ProxyURL)
	}
	if strings.TrimSpace(pcfg.OAIDeviceID) != "" {
		bcfg.OAIDeviceID = strings.TrimSpace(pcfg.OAIDeviceID)
	} else {
		bcfg.OAIDeviceID = loadOrCreateDeviceID(dataDir)
	}
	if pcfg.UpstreamTimeoutSec > 0 {
		bcfg.UpstreamTimeout = time.Duration(pcfg.UpstreamTimeoutSec) * time.Second
	}
	if pcfg.TimezoneOffsetMin != 0 {
		bcfg.TimezoneOffsetMin = pcfg.TimezoneOffsetMin
	}
	bcfg.AnonFallback = boolOrDefault(pcfg.AnonFallback, true)

	return pcfg, bcfg, dataDir
}

func loadOrCreateDeviceID(dataDir string) string {
	path := filepath.Join(dataDir, "device_id")
	if raw, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	id := bridge.NewUUID()
	_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	return id
}

func parseFlatYAML(src string, out *PluginConfig) {
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if hashIdx := strings.Index(val, " #"); hashIdx >= 0 {
			val = strings.TrimSpace(val[:hashIdx])
		}
		val = strings.Trim(val, `"'`)

		switch strings.ToLower(key) {
		case "data_dir":
			if val != "" {
				out.DataDir = val
			}
		case "model_prefix":
			out.ModelPrefix = val
		case "route_unprefixed_models":
			if b, err := strconv.ParseBool(val); err == nil {
				out.RouteUnprefixedModels = &b
			}
		case "anon_fallback":
			if b, err := strconv.ParseBool(val); err == nil {
				out.AnonFallback = &b
			}
		case "base_url":
			if val != "" {
				out.BaseURL = val
			}
		case "anon_base_url":
			if val != "" {
				out.AnonBaseURL = val
			}
		case "proxy_url":
			out.ProxyURL = val
		case "oai_device_id":
			if val != "" {
				out.OAIDeviceID = val
			}
		case "upstream_timeout_sec":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				out.UpstreamTimeoutSec = n
			}
		case "timezone_offset_min":
			if n, err := strconv.Atoi(val); err == nil {
				out.TimezoneOffsetMin = n
			}
		}
	}
}

func StripModelPrefix(model, prefix string) string {
	m := strings.TrimSpace(model)
	lower := strings.ToLower(m)
	candidates := []string{
		strings.ToLower(strings.TrimSpace(prefix)),
		"chatgpt-bridge/",
		"chatgpt-android/",
	}
	for _, pfx := range candidates {
		if pfx != "" && strings.HasPrefix(lower, pfx) {
			return strings.TrimSpace(m[len(pfx):])
		}
	}
	return m
}
