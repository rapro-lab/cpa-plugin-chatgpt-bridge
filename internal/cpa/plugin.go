package cpa

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginabi"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

type HostCallFunc func(method string, payload []byte) ([]byte, error)

type Plugin struct {
	mu                   sync.RWMutex
	ctx                  context.Context
	cancel               context.CancelFunc
	pluginCfg            PluginConfig
	bridgeCfg            bridge.Config
	dataDir              string
	runtime              *bridge.Runtime
	hostCall             HostCallFunc
	serviceStopped       atomic.Bool
	lastModelSyncAttempt time.Time
}

func NewPlugin(hostCall HostCallFunc) *Plugin {
	ctx, cancel := context.WithCancel(context.Background())
	return &Plugin{
		ctx:       ctx,
		cancel:    cancel,
		pluginCfg: DefaultPluginConfig(),
		hostCall:  hostCall,
	}
}

func (p *Plugin) SetHostCall(fn HostCallFunc) {
	p.mu.Lock()
	p.hostCall = fn
	p.mu.Unlock()
}

func (p *Plugin) Config() PluginConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.pluginCfg
}

func (p *Plugin) Runtime() (*bridge.Runtime, error) {
	if p.serviceStopped.Load() {
		return nil, pluginabi.NewError("service_stopped", "chatgpt-bridge plugin is currently stopped", 503)
	}
	p.mu.RLock()
	rt := p.runtime
	p.mu.RUnlock()
	if rt != nil {
		return rt, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.runtime != nil {
		return p.runtime, nil
	}
	pcfg, bcfg, dataDir := ParsePluginConfig(nil)
	p.pluginCfg = pcfg
	p.bridgeCfg = bcfg
	p.dataDir = dataDir
	p.runtime = bridge.NewRuntime(bcfg)
	return p.runtime, nil
}

func (p *Plugin) callHost(method string, req any) (json.RawMessage, error) {
	p.mu.RLock()
	fn := p.hostCall
	p.mu.RUnlock()
	if fn == nil {
		return nil, fmt.Errorf("host callback not available")
	}
	var payload []byte
	if req != nil {
		var err error
		payload, err = json.Marshal(req)
		if err != nil {
			return nil, err
		}
	}
	rawResp, err := fn(method, payload)
	if err != nil {
		return nil, err
	}
	var env pluginabi.Envelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		return nil, err
	}
	if !env.OK {
		if env.Error != nil {
			return nil, env.Error
		}
		return nil, fmt.Errorf("host call %s failed", method)
	}
	return env.Result, nil
}

type rpcLifecycleRequest struct {
	ConfigYAML    []byte `json:"config_yaml"`
	SchemaVersion uint32 `json:"schema_version"`
}

type rpcRegistration struct {
	SchemaVersion uint32             `json:"schema_version"`
	Metadata      pluginapi.Metadata `json:"metadata"`
	Capabilities  rpcCapabilities    `json:"capabilities"`
}

type rpcCapabilities struct {
	ModelProvider         bool                         `json:"model_provider"`
	AuthProvider          bool                         `json:"auth_provider"`
	ModelRouter           bool                         `json:"model_router"`
	Executor              bool                         `json:"executor"`
	ExecutorModelScope    pluginapi.ExecutorModelScope `json:"executor_model_scope"`
	ExecutorInputFormats  []string                     `json:"executor_input_formats,omitempty"`
	ExecutorOutputFormats []string                     `json:"executor_output_formats,omitempty"`
	CommandLinePlugin     bool                         `json:"command_line_plugin"`
	ManagementAPI         bool                         `json:"management_api"`
}

func (p *Plugin) HandleMethod(method string, raw []byte) (any, error) {
	switch strings.TrimSpace(method) {
	case pluginabi.MethodPluginRegister:
		return p.handleRegister(raw)
	case pluginabi.MethodPluginReconfigure, "plugin.reload":
		return p.handleReload(raw)
	case pluginabi.MethodPluginQuiesce, "plugin.stop":
		return p.handleQuiesce()
	case pluginabi.MethodPluginShutdown:
		return p.handleShutdown()

	// Auth Provider
	case pluginabi.MethodAuthIdentifier:
		return p.handleAuthIdentifier()
	case pluginabi.MethodAuthParse:
		return p.handleAuthParse(raw)
	case pluginabi.MethodAuthLoginStart:
		return p.handleAuthLoginStart(raw)
	case pluginabi.MethodAuthLoginPoll:
		return p.handleAuthLoginPoll(raw)
	case pluginabi.MethodAuthRefresh:
		return p.handleAuthRefresh(raw)

	// Model Provider & Router
	case pluginabi.MethodModelStatic:
		return p.handleModelStatic(raw)
	case pluginabi.MethodModelForAuth:
		return p.handleModelForAuth(raw)
	case pluginabi.MethodModelRoute:
		return p.handleModelRoute(raw)

	// Executor
	case pluginabi.MethodExecutorIdentifier, "executor.prepare":
		return p.handleExecutorIdentifier()
	case pluginabi.MethodExecutorExecute:
		return p.handleExecutorExecute(raw)
	case pluginabi.MethodExecutorExecuteStream:
		return p.handleExecutorExecuteStream(raw)
	case pluginabi.MethodExecutorCountTokens:
		return p.handleExecutorCountTokens(raw)
	case pluginabi.MethodExecutorHTTPRequest, "executor.http":
		return p.handleExecutorHTTPRequest(raw)

	// CLI & Management API
	case pluginabi.MethodCommandLineRegister, "cli.register":
		return p.handleCLIRegister()
	case pluginabi.MethodCommandLineExecute, "cli.execute":
		return p.handleCLIRun(raw)
	case pluginabi.MethodManagementRegister, "management.routes":
		return p.handleManagementRegister()
	case pluginabi.MethodManagementHandle:
		return p.handleManagementHandle(raw)

	default:
		return nil, pluginabi.NewError("unsupported_method", fmt.Sprintf("unsupported plugin method %s", method), 501)
	}
}

func (p *Plugin) handleRegister(raw []byte) (any, error) {
	var req rpcLifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			var alt struct {
				ConfigYAML string `json:"config_yaml"`
			}
			if json.Unmarshal(raw, &alt) == nil && alt.ConfigYAML != "" {
				req.ConfigYAML = []byte(alt.ConfigYAML)
			}
		}
	}

	pcfg, bcfg, dataDir := ParsePluginConfig(req.ConfigYAML)
	p.mu.Lock()
	p.pluginCfg = pcfg
	p.bridgeCfg = bcfg
	p.dataDir = dataDir
	p.serviceStopped.Store(false)
	if p.runtime == nil {
		p.runtime = bridge.NewRuntime(bcfg)
	} else {
		p.runtime.Cfg = bcfg
		p.runtime.Client.UpdateConfig(bcfg)
	}
	p.mu.Unlock()

	return rpcRegistration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             PluginID,
			Version:          PluginVersion,
			Author:           "rapro-lab",
			GitHubRepository: "https://github.com/rapro-lab/cpa-plugin-chatgpt-bridge",
			ConfigFields:     ConfigFieldsMetadata(),
		},
		Capabilities: rpcCapabilities{
			ModelProvider:         true,
			AuthProvider:          true,
			ModelRouter:           true,
			Executor:              true,
			ExecutorModelScope:    pluginapi.ExecutorModelScopeBoth,
			ExecutorInputFormats:  []string{"openai"},
			ExecutorOutputFormats: []string{"openai"},
			CommandLinePlugin:     true,
			ManagementAPI:         true,
		},
	}, nil
}

func (p *Plugin) handleReload(raw []byte) (any, error) {
	return p.handleRegister(raw)
}

func (p *Plugin) handleQuiesce() (any, error) {
	p.serviceStopped.Store(true)
	return map[string]any{"status": "quiesced"}, nil
}

func (p *Plugin) handleShutdown() (any, error) {
	p.serviceStopped.Store(true)
	p.cancel()
	return map[string]any{"status": "shutdown"}, nil
}
