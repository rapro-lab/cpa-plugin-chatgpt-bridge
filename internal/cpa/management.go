package cpa

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

func (p *Plugin) handleCLIRegister() (any, error) {
	return pluginapi.CommandLineRegistrationResponse{
		Flags: []pluginapi.CommandLineFlag{
			{
				Name:         "chatgpt-bridge-status",
				Usage:        "Print ChatGPT Bridge plugin accounts, models, and session status",
				Type:         "bool",
				DefaultValue: "false",
			},
		},
	}, nil
}

func (p *Plugin) handleCLIRun(raw []byte) (any, error) {
	var req pluginapi.CommandLineExecutionRequest
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req)
	}
	rt, err := p.Runtime()
	if err != nil {
		return pluginapi.CommandLineExecutionResponse{
			Stderr:   []byte(err.Error() + "\n"),
			ExitCode: 1,
		}, nil
	}
	status := p.buildStatusPayload(rt)
	out, _ := json.MarshalIndent(status, "", "  ")
	out = append(out, '\n')
	return pluginapi.CommandLineExecutionResponse{
		Stdout: out,
	}, nil
}

func (p *Plugin) handleManagementRegister() (any, error) {
	return pluginapi.ManagementRegistrationResponse{
		Routes: []pluginapi.ManagementRoute{
			{Method: http.MethodGet, Path: "/chatgpt-bridge/status", Description: "ChatGPT Bridge plugin status"},
			{Method: http.MethodGet, Path: "/chatgpt-bridge/accounts", Description: "List synced ChatGPT accounts"},
			{Method: http.MethodGet, Path: "/chatgpt-bridge/models", Description: "List ChatGPT Android models"},
			{Method: http.MethodGet, Path: "/chatgpt-bridge/settings", Description: "Get live context and attachment settings"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/settings", Description: "Update live context and attachment settings"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/extension-sync", Description: "Sync ChatGPT accessToken from Chrome extension"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/accounts/delete", Description: "Delete a synced ChatGPT account"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/accounts/toggle", Description: "Enable or disable a synced ChatGPT account"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/cooldowns/clear", Description: "Clear cooldowns for all accounts"},
			{Method: http.MethodPost, Path: "/chatgpt-bridge/models/refresh", Description: "Refresh model catalog from ChatGPT Android API"},
		},
		Resources: []pluginapi.ResourceRoute{
			{
				Path:        "/manage",
				Menu:        "ChatGPT Bridge",
				Description: "Gerenciar contas ChatGPT, pareamento da extensão Chrome e catálogo de modelos",
			},
		},
	}, nil
}

func (p *Plugin) handleManagementHandle(raw []byte) (any, error) {
	var req pluginapi.ManagementRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]any{"error": "invalid management request"}), nil
	}

	path := strings.TrimSpace(req.Path)
	method := strings.ToUpper(strings.TrimSpace(req.Method))

	// Browser-navigable resource dashboard
	if method == http.MethodGet && (path == "/manage" || strings.HasSuffix(path, "/manage")) {
		headers := http.Header{}
		headers.Set("Content-Type", "text/html; charset=utf-8")
		headers.Set("Cache-Control", "no-store")
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK,
			Headers:    headers,
			Body:       []byte(managePageHTML),
		}, nil
	}

	rt, err := p.Runtime()
	if err != nil {
		return mgmtJSON(http.StatusServiceUnavailable, map[string]any{"error": err.Error()}), nil
	}

	sub := normalizeMgmtSubPath(path)
	switch {
	case method == http.MethodGet && sub == "/status":
		return mgmtJSON(http.StatusOK, p.buildStatusPayload(rt)), nil

	case method == http.MethodGet && sub == "/accounts":
		return mgmtJSON(http.StatusOK, map[string]any{
			"accounts": serializeAccounts(rt.Accounts.List()),
		}), nil

	case method == http.MethodGet && sub == "/models":
		return mgmtJSON(http.StatusOK, map[string]any{
			"models": rt.Catalog.List(),
		}), nil

	case method == http.MethodGet && sub == "/settings":
		return mgmtJSON(http.StatusOK, map[string]any{
			"settings": rt.Settings.Get(),
			"defaults": bridge.DefaultRuntimeSettings(),
		}), nil

	case method == http.MethodPost && sub == "/settings":
		return p.handleSettingsUpdate(rt, req.Body), nil

	case method == http.MethodPost && sub == "/extension-sync":
		return p.handleExtensionSync(rt, req.Body), nil

	case method == http.MethodPost && sub == "/accounts/delete":
		var payload struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(req.Body, &payload); err != nil || strings.TrimSpace(payload.ID) == "" {
			return mgmtJSON(http.StatusBadRequest, map[string]any{"error": "id is required"}), nil
		}
		deleted := rt.Accounts.Delete(payload.ID)
		return mgmtJSON(http.StatusOK, map[string]any{"success": deleted, "id": payload.ID}), nil

	case method == http.MethodPost && sub == "/accounts/toggle":
		var payload struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(req.Body, &payload); err != nil || strings.TrimSpace(payload.ID) == "" {
			return mgmtJSON(http.StatusBadRequest, map[string]any{"error": "id is required"}), nil
		}
		updated := rt.Accounts.SetEnabled(payload.ID, payload.Enabled)
		return mgmtJSON(http.StatusOK, map[string]any{"success": updated, "id": payload.ID, "enabled": payload.Enabled}), nil

	case method == http.MethodPost && sub == "/cooldowns/clear":
		rt.Accounts.ClearCooldowns()
		return mgmtJSON(http.StatusOK, map[string]any{"success": true}), nil

	case method == http.MethodPost && sub == "/models/refresh":
		token := ""
		if rec, ok := rt.Accounts.PickReady(""); ok {
			token = rec.AccessToken
		}
		ctx, cancel := context.WithTimeout(p.ctx, 20*time.Second)
		defer cancel()
		models, fetchErr := rt.Client.FetchModels(ctx, token)
		if fetchErr != nil {
			return mgmtJSON(http.StatusBadGateway, map[string]any{"error": fetchErr.Error()}), nil
		}
		rt.Catalog.UpsertRemote(models)
		return mgmtJSON(http.StatusOK, map[string]any{
			"success": true,
			"count":   len(rt.Catalog.List()),
		}), nil

	default:
		return mgmtJSON(http.StatusNotFound, map[string]any{
			"error": fmt.Sprintf("unknown chatgpt-bridge management route: %s %s", method, path),
		}), nil
	}
}

type extensionSyncRequest struct {
	AccessToken string `json:"accessToken"`
	Token       string `json:"token"`
	AccessSnake string `json:"access_token"`
	Email       string `json:"email"`
	Label       string `json:"label"`
	Source      string `json:"source"`
}

func (p *Plugin) handleExtensionSync(rt *bridge.Runtime, body []byte) pluginapi.ManagementResponse {
	var req extensionSyncRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]any{"success": false, "error": "invalid JSON body"})
	}
	token := strings.TrimSpace(req.AccessToken)
	if token == "" {
		token = strings.TrimSpace(req.AccessSnake)
	}
	if token == "" {
		token = strings.TrimSpace(req.Token)
	}
	if token == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]any{"success": false, "error": "accessToken is required"})
	}

	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "extension-http"
	}

	rec, action := rt.Accounts.UpsertToken(token, req.Email, req.Label, source)
	// Best-effort sync to CPA's host auth store so CPA's Auth panel also lists it.
	hostSynced := false
	if err := p.SyncAccountToHostAuth(rec); err == nil {
		hostSynced = true
	}

	return mgmtJSON(http.StatusOK, map[string]any{
		"success":     true,
		"action":      action,
		"host_synced": hostSynced,
		"account":     serializeAccount(rec),
	})
}

func (p *Plugin) handleSettingsUpdate(rt *bridge.Runtime, body []byte) pluginapi.ManagementResponse {
	var payload struct {
		Reset              bool    `json:"reset"`
		MaxPromptChars     *int    `json:"max_prompt_chars"`
		MaxSystemChars     *int    `json:"max_system_chars"`
		ModelContextTokens *int64  `json:"model_context_tokens"`
		LargePromptMode    *string `json:"large_prompt_mode"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &payload); err != nil {
			return mgmtJSON(http.StatusBadRequest, map[string]any{"success": false, "error": "invalid JSON body"})
		}
	}
	if payload.Reset {
		updated := rt.Settings.Reset()
		return mgmtJSON(http.StatusOK, map[string]any{
			"success":  true,
			"settings": updated,
		})
	}
	cur := rt.Settings.Get()
	if payload.MaxPromptChars != nil {
		cur.MaxPromptChars = *payload.MaxPromptChars
	}
	if payload.MaxSystemChars != nil {
		cur.MaxSystemChars = *payload.MaxSystemChars
	}
	if payload.ModelContextTokens != nil {
		cur.ModelContextTokens = *payload.ModelContextTokens
	}
	if payload.LargePromptMode != nil {
		cur.LargePromptMode = *payload.LargePromptMode
	}
	updated := rt.Settings.Update(cur)
	return mgmtJSON(http.StatusOK, map[string]any{
		"success":  true,
		"settings": updated,
	})
}

func (p *Plugin) buildStatusPayload(rt *bridge.Runtime) map[string]any {
	accounts := rt.Accounts.List()
	ready := 0
	for _, a := range accounts {
		if a.IsReady() {
			ready++
		}
	}
	cfg := p.Config()
	return map[string]any{
		"plugin":                  PluginID,
		"version":                 PluginVersion,
		"provider":                ProviderID,
		"model_prefix":            cfg.ModelPrefix,
		"route_unprefixed_models": boolOrDefault(cfg.RouteUnprefixedModels, true),
		"anon_fallback":           rt.Cfg.AnonFallback,
		"total_accounts":          len(accounts),
		"ready_accounts":          ready,
		"models_count":            len(rt.Catalog.List()),
		"sessions_count":          rt.Sessions.Count(),
		"settings":                rt.Settings.Get(),
	}
}

func serializeAccounts(list []bridge.AccountRecord) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, serializeAccount(a))
	}
	return out
}

func serializeAccount(a bridge.AccountRecord) map[string]any {
	inCooldown := !a.CooldownUntil.IsZero() && time.Now().Before(a.CooldownUntil)
	m := map[string]any{
		"id":          a.ID,
		"email":       a.Email,
		"label":       a.Label,
		"source":      a.Source,
		"enabled":     a.Enabled,
		"ready":       a.IsReady(),
		"expired":     a.IsExpired(),
		"in_cooldown": inCooldown,
		"updated_at":  a.UpdatedAt.Format(time.RFC3339),
	}
	if !a.ExpiresAt.IsZero() {
		m["expires_at"] = a.ExpiresAt.Format(time.RFC3339)
	}
	if inCooldown {
		m["cooldown_until"] = a.CooldownUntil.Format(time.RFC3339)
	}
	if a.LastError != "" {
		m["last_error"] = a.LastError
	}
	return m
}

func normalizeMgmtSubPath(path string) string {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "/v0/management")
	p = strings.TrimPrefix(p, "/chatgpt-bridge")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

func mgmtJSON(status int, payload any) pluginapi.ManagementResponse {
	raw, _ := json.Marshal(payload)
	headers := http.Header{}
	headers.Set("Content-Type", "application/json; charset=utf-8")
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers:    headers,
		Body:       raw,
	}
}