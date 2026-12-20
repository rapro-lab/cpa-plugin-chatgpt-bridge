package cpa

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginabi"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

type rpcIdentifierResponse struct {
	Identifier          string   `json:"identifier"`
	Identifiers         []string `json:"identifiers,omitempty"`
	CredentialProviders []string `json:"credential_providers,omitempty"`
}

// AuthFilePayload is the JSON structure persisted in CLIProxyAPI's auths/ directory.
type AuthFilePayload struct {
	Type        string `json:"type"`
	Provider    string `json:"provider,omitempty"`
	AccountID   string `json:"account_id,omitempty"`
	Email       string `json:"email,omitempty"`
	Label       string `json:"label,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
	Source      string `json:"source,omitempty"`
	Disabled    *bool  `json:"disabled,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

func isChatGPTBridgeProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "chatgpt-bridge", "chatgpt-android", "chatgptbridge":
		return true
	default:
		return false
	}
}

func (p *Plugin) handleAuthIdentifier() (any, error) {
	return rpcIdentifierResponse{
		Identifier:          ProviderID,
		Identifiers:         []string{ProviderID},
		CredentialProviders: []string{ProviderID, "chatgpt-android"},
	}, nil
}

func (p *Plugin) handleAuthParse(raw []byte) (any, error) {
	var req pluginapi.AuthParseRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode auth.parse request: %w", err)
	}

	var payload AuthFilePayload
	if len(req.RawJSON) > 0 {
		_ = json.Unmarshal(req.RawJSON, &payload)
	}

	baseName := strings.ToLower(filepath.Base(strings.TrimSpace(req.FileName)))
	if baseName == "accounts.json" || baseName == "sessions.json" {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}

	matched := isChatGPTBridgeProvider(payload.Type) ||
		isChatGPTBridgeProvider(payload.Provider) ||
		strings.HasPrefix(baseName, "chatgpt-bridge-")

	if !matched || strings.TrimSpace(payload.AccessToken) == "" {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}

	rt, err := p.Runtime()
	if err != nil {
		return nil, err
	}

	source := payload.Source
	if source == "" {
		source = "auth-file"
	}
	rec, _ := rt.Accounts.UpsertToken(payload.AccessToken, payload.Email, payload.Label, source)
	if payload.Disabled != nil && *payload.Disabled {
		rt.Accounts.SetEnabled(rec.ID, false)
		rec.Enabled = false
	}

	authData := buildAuthData(rec, req.FileName)
	return pluginapi.AuthParseResponse{
		Handled: true,
		Auth:    authData,
	}, nil
}

func (p *Plugin) handleAuthLoginStart(raw []byte) (any, error) {
	return pluginapi.AuthLoginStartResponse{
		Provider:  ProviderID,
		URL:       "https://chatgpt.com",
		State:     bridge.NewUUID(),
		ExpiresAt: time.Now().Add(10 * time.Minute),
		Metadata: map[string]any{
			"instructions": "Open chatgpt.com in Chrome with the ChatGPT Bridge extension installed, or sync via /v0/resource/plugins/chatgpt-bridge/manage.",
		},
	}, nil
}

func (p *Plugin) handleAuthLoginPoll(raw []byte) (any, error) {
	rt, err := p.Runtime()
	if err != nil {
		return nil, err
	}
	if rec, ok := rt.Accounts.PickReady(""); ok {
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusSuccess,
			Message: "Synced ChatGPT account ready",
			Auth:    buildAuthData(rec, ""),
		}, nil
	}
	return pluginapi.AuthLoginPollResponse{
		Status:  pluginapi.AuthLoginStatusPending,
		Message: "Waiting for ChatGPT token sync from Chrome extension...",
	}, nil
}

func (p *Plugin) handleAuthRefresh(raw []byte) (any, error) {
	var req pluginapi.AuthRefreshRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	rt, err := p.Runtime()
	if err != nil {
		return nil, err
	}
	accID := extractAccountIDFromAuth(req.StorageJSON, req.Metadata, req.Attributes)
	if rec, ok := rt.Accounts.Get(accID); ok {
		return pluginapi.AuthRefreshResponse{
			Auth:             buildAuthData(rec, ""),
			NextRefreshAfter: time.Now().Add(30 * time.Minute),
		}, nil
	}
	return pluginapi.AuthRefreshResponse{
		NextRefreshAfter: time.Now().Add(30 * time.Minute),
	}, nil
}

func buildAuthData(rec bridge.AccountRecord, fileName string) pluginapi.AuthData {
	if strings.TrimSpace(fileName) == "" {
		safeID := strings.NewReplacer("@", "_at_", ".", "_", "/", "_", "\\", "_", ":", "_").Replace(rec.ID)
		fileName = fmt.Sprintf("chatgpt-bridge-%s.json", safeID)
	}
	disabled := !rec.Enabled
	payload := AuthFilePayload{
		Type:        ProviderID,
		Provider:    ProviderID,
		AccountID:   rec.ID,
		Email:       rec.Email,
		Label:       rec.Label,
		AccessToken: rec.AccessToken,
		Source:      rec.Source,
		Disabled:    &disabled,
		UpdatedAt:   rec.UpdatedAt.Format(time.RFC3339),
	}
	if !rec.ExpiresAt.IsZero() {
		payload.ExpiresAt = rec.ExpiresAt.Format(time.RFC3339)
	}
	raw, _ := json.MarshalIndent(payload, "", "  ")
	return pluginapi.AuthData{
		Provider:    ProviderID,
		ID:          rec.ID,
		FileName:    fileName,
		Label:       rec.Label,
		Disabled:    disabled,
		StorageJSON: raw,
		Metadata: map[string]any{
			"email":      rec.Email,
			"account_id": rec.ID,
			"source":     rec.Source,
		},
		Attributes: map[string]string{
			"account_id": rec.ID,
			"email":      rec.Email,
		},
		NextRefreshAfter: time.Now().Add(30 * time.Minute),
	}
}

func (p *Plugin) SyncAccountToHostAuth(rec bridge.AccountRecord) error {
	authData := buildAuthData(rec, "")
	req := pluginapi.HostAuthSaveRequest{
		Name: authData.FileName,
		JSON: json.RawMessage(authData.StorageJSON),
	}
	_, err := p.callHost(pluginabi.MethodHostAuthSave, req)
	return err
}

func extractAccountIDFromAuth(storageJSON []byte, meta map[string]any, attrs map[string]string) string {
	if attrs != nil {
		if id := strings.TrimSpace(attrs["account_id"]); id != "" {
			return id
		}
		if id := strings.TrimSpace(attrs["email"]); id != "" {
			return id
		}
	}
	if meta != nil {
		if id, ok := meta["account_id"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
		if id, ok := meta["email"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if len(storageJSON) > 0 {
		var payload AuthFilePayload
		if json.Unmarshal(storageJSON, &payload) == nil {
			if strings.TrimSpace(payload.AccountID) != "" {
				return strings.TrimSpace(payload.AccountID)
			}
			if strings.TrimSpace(payload.Email) != "" {
				return strings.TrimSpace(payload.Email)
			}
		}
	}
	return ""
}
