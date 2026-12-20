package cpa

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

func (p *Plugin) ensureLiveModels(rt *bridge.Runtime) {
	if rt == nil || rt.Catalog.HasLiveSync() {
		return
	}
	rec, ok := rt.Accounts.PickReady("")
	if !ok || strings.TrimSpace(rec.AccessToken) == "" {
		return
	}
	p.mu.Lock()
	if !p.lastModelSyncAttempt.IsZero() && time.Since(p.lastModelSyncAttempt) < time.Minute {
		p.mu.Unlock()
		return
	}
	p.lastModelSyncAttempt = time.Now()
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(p.ctx, 8*time.Second)
	defer cancel()
	if models, err := rt.Client.FetchModels(ctx, rec.AccessToken); err == nil && len(models) > 0 {
		rt.Catalog.UpsertRemote(models)
	}
}

func (p *Plugin) collectPluginModels() []pluginapi.ModelInfo {
	rt, err := p.Runtime()
	if err != nil {
		return nil
	}
	p.ensureLiveModels(rt)
	prefix := strings.TrimSpace(p.Config().ModelPrefix)
	now := time.Now().Unix()
	list := rt.Catalog.List()
	out := make([]pluginapi.ModelInfo, 0, len(list)*2)

	settings := rt.Settings.Get()
	for _, m := range list {
		var safeLimit int64
		if settings.LargePromptMode == bridge.LargePromptModeAttachment {
			safeLimit = settings.ModelContextTokens
		} else {
			safeLimit = bridge.EffectiveInputTokenLimitWithCap(m.MaxTokens, settings.ModelContextTokens)
		}
		info := pluginapi.ModelInfo{
			ID:                        m.ID,
			Object:                    "model",
			Created:                   now,
			OwnedBy:                   "openai",
			Type:                      ProviderID,
			DisplayName:               m.DisplayName,
			Name:                      m.ID,
			Description:               m.Description,
			ContextLength:             safeLimit,
			InputTokenLimit:           safeLimit,
			MaxCompletionTokens:       safeLimit,
			SupportedInputModalities:  []string{"text"},
			SupportedOutputModalities: []string{"text"},
		}
		if boolOrDefault(p.Config().RouteUnprefixedModels, true) {
			out = append(out, info)
		}
		if prefix != "" {
			prefixed := info
			prefixed.ID = prefix + m.ID
			prefixed.DisplayName = m.DisplayName + " (Bridge)"
			out = append(out, prefixed)
		}
	}
	return out
}

func (p *Plugin) handleModelStatic(raw []byte) (any, error) {
	return pluginapi.ModelResponse{
		Provider: ProviderID,
		Models:   p.collectPluginModels(),
	}, nil
}

func (p *Plugin) handleModelForAuth(raw []byte) (any, error) {
	var req pluginapi.AuthModelRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if !isChatGPTBridgeProvider(req.AuthProvider) {
		var payload AuthFilePayload
		if len(req.StorageJSON) > 0 {
			_ = json.Unmarshal(req.StorageJSON, &payload)
		}
		if !isChatGPTBridgeProvider(payload.Type) && !isChatGPTBridgeProvider(payload.Provider) {
			return pluginapi.ModelResponse{}, nil
		}
	}
	return pluginapi.ModelResponse{
		Provider: ProviderID,
		Models:   p.collectPluginModels(),
	}, nil
}

func (p *Plugin) handleModelRoute(raw []byte) (any, error) {
	var req pluginapi.ModelRouteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(req.RequestedModel)
	if model == "" || p.serviceStopped.Load() {
		return pluginapi.ModelRouteResponse{Handled: false}, nil
	}

	prefix := strings.TrimSpace(p.Config().ModelPrefix)
	lower := strings.ToLower(model)
	for _, pfx := range []string{strings.ToLower(prefix), "chatgpt-bridge/", "chatgpt-android/"} {
		if pfx != "" && strings.HasPrefix(lower, pfx) {
			clean := strings.TrimSpace(model[len(pfx):])
			if clean == "" {
				continue
			}
			return pluginapi.ModelRouteResponse{
				Handled:     true,
				TargetKind:  pluginapi.ModelRouteTargetSelf,
				Target:      PluginID,
				TargetModel: clean,
				Reason:      "routed prefixed ChatGPT Bridge model",
			}, nil
		}
	}

	rt, err := p.Runtime()
	if err != nil {
		return pluginapi.ModelRouteResponse{Handled: false}, nil
	}

	if boolOrDefault(p.Config().RouteUnprefixedModels, true) && rt.Catalog.Has(model) {
		if rt.Accounts.HasReady() || boolOrDefault(p.Config().AnonFallback, true) {
			return pluginapi.ModelRouteResponse{
				Handled:     true,
				TargetKind:  pluginapi.ModelRouteTargetSelf,
				Target:      PluginID,
				TargetModel: model,
				Reason:      "routed unprefixed ChatGPT Android model to chatgpt-bridge",
			}, nil
		}
	}

	return pluginapi.ModelRouteResponse{Handled: false}, nil
}
