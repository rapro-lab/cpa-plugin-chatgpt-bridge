package cpa

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginabi"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

func TestPluginLifecycleAndExtensionSync(t *testing.T) {
	dir := t.TempDir()
	hostSaved := false
	p := NewPlugin(func(method string, payload []byte) ([]byte, error) {
		if method == pluginabi.MethodHostAuthSave {
			hostSaved = true
			return json.Marshal(pluginabi.Envelope{OK: true, Result: json.RawMessage(`{"name":"ok.json"}`)})
		}
		return json.Marshal(pluginabi.Envelope{OK: true})
	})

	// 1. Register plugin with temp data_dir
	regReq, _ := json.Marshal(map[string]any{
		"config_yaml":    []byte("data_dir: " + dir + "\nroute_unprefixed_models: true\n"),
		"schema_version": pluginabi.SchemaVersion,
	})
	regResp, err := p.HandleMethod(pluginabi.MethodPluginRegister, regReq)
	if err != nil {
		t.Fatalf("plugin.register failed: %v", err)
	}
	reg, ok := regResp.(rpcRegistration)
	if !ok || reg.Metadata.Name != PluginID || !reg.Capabilities.Executor || !reg.Capabilities.ManagementAPI {
		t.Fatalf("unexpected registration: %+v", regResp)
	}

	// 1b. Reconfigure must also return full rpcRegistration (metadata + capabilities)
	reconfReq, _ := json.Marshal(map[string]any{
		"config_yaml":    "data_dir: " + dir + "\nroute_unprefixed_models: true\n",
		"schema_version": pluginabi.SchemaVersion,
	})
	reconfResp, err := p.HandleMethod(pluginabi.MethodPluginReconfigure, reconfReq)
	if err != nil {
		t.Fatalf("plugin.reconfigure failed: %v", err)
	}
	reconf, ok := reconfResp.(rpcRegistration)
	if !ok || reconf.Metadata.Name != PluginID || !reconf.Capabilities.ModelProvider || !reconf.Capabilities.Executor {
		t.Fatalf("unexpected reconfigure registration: %+v", reconfResp)
	}

	// 2. Check model routing for prefixed and unprefixed ChatGPT Android slugs
	routeReq, _ := json.Marshal(pluginapi.ModelRouteRequest{RequestedModel: "chatgpt-bridge/gpt-5-3"})
	routeResp, err := p.HandleMethod(pluginabi.MethodModelRoute, routeReq)
	if err != nil {
		t.Fatalf("model.route failed: %v", err)
	}
	rr := routeResp.(pluginapi.ModelRouteResponse)
	if !rr.Handled || rr.TargetKind != pluginapi.ModelRouteTargetSelf {
		t.Fatalf("expected prefixed model to route to self, got %+v", rr)
	}

	unprefixedReq, _ := json.Marshal(pluginapi.ModelRouteRequest{RequestedModel: "gpt-6-t-mini"})
	unprefixedResp, err := p.HandleMethod(pluginabi.MethodModelRoute, unprefixedReq)
	if err != nil {
		t.Fatalf("model.route unprefixed failed: %v", err)
	}
	if !unprefixedResp.(pluginapi.ModelRouteResponse).Handled {
		t.Fatalf("expected unprefixed gpt-6-t-mini to be handled")
	}

	// 3. Test management /extension-sync endpoint
	claims, _ := json.Marshal(map[string]any{
		"exp": time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/profile": map[string]any{
			"email": "tester@example.com",
		},
	})
	fakeJWT := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
	syncBody, _ := json.Marshal(map[string]any{
		"accessToken": fakeJWT,
		"source":      "extension-http",
	})
	mgmtReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/chatgpt-bridge/extension-sync",
		Body:   syncBody,
	})
	mgmtRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, mgmtReq)
	if err != nil {
		t.Fatalf("management.handle extension-sync failed: %v", err)
	}
	mgmtResp := mgmtRespAny.(pluginapi.ManagementResponse)
	if mgmtResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from extension-sync, got %d: %s", mgmtResp.StatusCode, string(mgmtResp.Body))
	}
	if !hostSaved {
		t.Fatalf("expected SyncAccountToHostAuth to call host.auth.save")
	}

	// 4. Verify /status reflects the synced account
	statusReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   "/v0/management/chatgpt-bridge/status",
	})
	statusRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, statusReq)
	if err != nil {
		t.Fatalf("management.handle status failed: %v", err)
	}
	statusResp := statusRespAny.(pluginapi.ManagementResponse)
	if !strings.Contains(string(statusResp.Body), `"ready_accounts":1`) {
		t.Fatalf("expected ready_accounts:1 in status body, got %s", string(statusResp.Body))
	}

	// 5. Verify embedded Web UI /manage returns HTML
	uiReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   "/manage",
	})
	uiRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, uiReq)
	if err != nil {
		t.Fatalf("management.handle /manage failed: %v", err)
	}
	uiResp := uiRespAny.(pluginapi.ManagementResponse)
	if uiResp.StatusCode != http.StatusOK || !strings.Contains(string(uiResp.Body), "ChatGPT Bridge") || !strings.Contains(string(uiResp.Body), "cfgLargeMode") {
		t.Fatalf("expected HTML dashboard with settings card, got status=%d", uiResp.StatusCode)
	}

	// 6. Verify GET/POST /settings live update and model catalog context reflection
	getSetReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   "/v0/management/chatgpt-bridge/settings",
	})
	getSetRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, getSetReq)
	if err != nil {
		t.Fatalf("management.handle GET /settings failed: %v", err)
	}
	getSetResp := getSetRespAny.(pluginapi.ManagementResponse)
	if getSetResp.StatusCode != http.StatusOK || !strings.Contains(string(getSetResp.Body), `"large_prompt_mode":"truncate"`) {
		t.Fatalf("unexpected GET /settings response: %d %s", getSetResp.StatusCode, string(getSetResp.Body))
	}

	postSetBody, _ := json.Marshal(map[string]any{
		"large_prompt_mode":    "attachment",
		"max_prompt_chars":     100000,
		"max_system_chars":     24000,
		"model_context_tokens": 128000,
	})
	postSetReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/chatgpt-bridge/settings",
		Body:   postSetBody,
	})
	postSetRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, postSetReq)
	if err != nil {
		t.Fatalf("management.handle POST /settings failed: %v", err)
	}
	postSetResp := postSetRespAny.(pluginapi.ManagementResponse)
	if postSetResp.StatusCode != http.StatusOK || !strings.Contains(string(postSetResp.Body), `"large_prompt_mode":"attachment"`) {
		t.Fatalf("unexpected POST /settings response: %d %s", postSetResp.StatusCode, string(postSetResp.Body))
	}

	// Model catalog should immediately advertise 128000 context tokens
	modelsRespAny, err := p.HandleMethod(pluginabi.MethodModelStatic, nil)
	if err != nil {
		t.Fatalf("model.static failed: %v", err)
	}
	modelsResp := modelsRespAny.(pluginapi.ModelResponse)
	if len(modelsResp.Models) == 0 || modelsResp.Models[0].ContextLength != 128000 {
		t.Fatalf("expected updated model context_length=128000, got %+v", modelsResp.Models)
	}

	// Reset settings back to defaults
	resetReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/chatgpt-bridge/settings",
		Body:   []byte(`{"reset":true}`),
	})
	resetRespAny, err := p.HandleMethod(pluginabi.MethodManagementHandle, resetReq)
	if err != nil {
		t.Fatalf("management.handle POST /settings reset failed: %v", err)
	}
	resetResp := resetRespAny.(pluginapi.ManagementResponse)
	if resetResp.StatusCode != http.StatusOK || !strings.Contains(string(resetResp.Body), `"model_context_tokens":20000`) {
		t.Fatalf("unexpected POST /settings reset response: %d %s", resetResp.StatusCode, string(resetResp.Body))
	}
}