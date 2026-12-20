package cpa

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/bridge"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginabi"
	"github.com/rapro-lab/cpa-plugin-chatgpt-bridge/internal/pluginapi"
)

type rpcExecutorRequest struct {
	pluginapi.ExecutorRequest
	StreamID       string `json:"stream_id,omitempty"`
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

type rpcExecutorStreamResponse struct {
	Headers http.Header                     `json:"headers,omitempty"`
	Chunks  []pluginapi.ExecutorStreamChunk `json:"chunks,omitempty"`
}

func (p *Plugin) handleExecutorIdentifier() (any, error) {
	return rpcIdentifierResponse{
		Identifier:          ProviderID,
		Identifiers:         []string{ProviderID, "chatgpt-android"},
		CredentialProviders: []string{ProviderID, "chatgpt-android"},
	}, nil
}

func (p *Plugin) decodeOpenAIRequest(req pluginapi.ExecutorRequest) (bridge.OpenAIRequest, error) {
	raw := req.Payload
	if len(raw) == 0 {
		raw = req.OriginalRequest
	}
	var openAIReq bridge.OpenAIRequest
	if err := json.Unmarshal(raw, &openAIReq); err != nil {
		return openAIReq, pluginabi.NewError("invalid_request", fmt.Sprintf("invalid OpenAI request JSON: %v", err), http.StatusBadRequest)
	}
	model := StripModelPrefix(req.Model, p.Config().ModelPrefix)
	if model == "" {
		model = StripModelPrefix(openAIReq.Model, p.Config().ModelPrefix)
	}
	if model == "" {
		model = bridge.DefaultModel
	}
	openAIReq.Model = model
	return openAIReq, nil
}

func (p *Plugin) handleExecutorExecute(raw []byte) (any, error) {
	var req rpcExecutorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode executor.execute request: %w", err)
	}
	rt, err := p.Runtime()
	if err != nil {
		return nil, err
	}
	openAIReq, err := p.decodeOpenAIRequest(req.ExecutorRequest)
	if err != nil {
		return nil, err
	}

	pinnedID := extractAccountIDFromAuth(req.StorageJSON, req.AuthMetadata, req.AuthAttributes)
	execCtx, cancel := context.WithCancel(p.ctx)
	defer cancel()

	res, statusCode, err := rt.ExecuteChatCompletion(execCtx, openAIReq, req.Headers, pinnedID, false, nil)
	if err != nil {
		return nil, newUpstreamPluginError(statusCode, err.Error())
	}

	reqID := "chatcmpl-" + strings.ReplaceAll(bridge.NewUUID(), "-", "")
	payload, err := json.Marshal(bridge.BuildOpenAIResponse(reqID, time.Now().Unix(), res))
	if err != nil {
		return nil, err
	}
	return pluginapi.ExecutorResponse{
		Payload: payload,
		Headers: http.Header{
			"Content-Type": []string{"application/json"},
		},
	}, nil
}

func (p *Plugin) handleExecutorExecuteStream(raw []byte) (any, error) {
	var req rpcExecutorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode executor.execute_stream request: %w", err)
	}
	rt, err := p.Runtime()
	if err != nil {
		return nil, err
	}
	openAIReq, err := p.decodeOpenAIRequest(req.ExecutorRequest)
	if err != nil {
		return nil, err
	}

	pinnedID := extractAccountIDFromAuth(req.StorageJSON, req.AuthMetadata, req.AuthAttributes)
	reqID := "chatcmpl-" + strings.ReplaceAll(bridge.NewUUID(), "-", "")
	created := time.Now().Unix()
	includeUsage := true
	if openAIReq.StreamOptions != nil && openAIReq.StreamOptions.IncludeUsage != nil {
		includeUsage = *openAIReq.StreamOptions.IncludeUsage
	}

	sseHeaders := http.Header{
		"Content-Type":  []string{"text/event-stream; charset=utf-8"},
		"Cache-Control": []string{"no-cache"},
		"Connection":    []string{"keep-alive"},
	}

	// Buffered mode when host did not supply a live StreamID
	if strings.TrimSpace(req.StreamID) == "" || p.hostCall == nil {
		execCtx, cancel := context.WithCancel(p.ctx)
		defer cancel()
		res, statusCode, err := rt.ExecuteChatCompletion(execCtx, openAIReq, req.Headers, pinnedID, false, nil)
		if err != nil {
			return nil, newUpstreamPluginError(statusCode, err.Error())
		}
		chunks := buildBufferedSSEChunks(reqID, created, res, includeUsage)
		return rpcExecutorStreamResponse{
			Headers: sseHeaders,
			Chunks:  chunks,
		}, nil
	}

	// Live streaming mode via host.stream.emit + host.stream.close
	streamID := req.StreamID
	rpcReturned := make(chan struct{})
	defer close(rpcReturned)

	go func() {
		<-rpcReturned
		streamCtx, cancel := context.WithCancel(p.ctx)
		defer cancel()

		sentRole := false
		emitChunk := func(chunk bridge.OpenAIChunk) error {
			return p.emitStreamChunk(streamID, bridge.FormatOpenAISSE(chunk))
		}

		// Emit initial assistant role chunk
		_ = emitChunk(bridge.OpenAIChunk{
			ID:      reqID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   openAIReq.Model,
			Choices: []bridge.OpenAIChunkChoice{
				{Index: 0, Delta: bridge.OpenAIChunkDelta{Role: "assistant"}},
			},
		})
		sentRole = true

		streamedAnyText := false
		res, statusCode, err := rt.ExecuteChatCompletion(streamCtx, openAIReq, req.Headers, pinnedID, true, func(delta string) error {
			streamedAnyText = true
			return emitChunk(bridge.OpenAIChunk{
				ID:      reqID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   openAIReq.Model,
				Choices: []bridge.OpenAIChunkChoice{
					{Index: 0, Delta: bridge.OpenAIChunkDelta{Content: delta}},
				},
			})
		})
		if err != nil {
			_ = p.closeStream(streamID, newUpstreamPluginError(statusCode, err.Error()))
			return
		}

		if !sentRole {
			_ = emitChunk(bridge.OpenAIChunk{
				ID:      reqID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   res.Model,
				Choices: []bridge.OpenAIChunkChoice{
					{Index: 0, Delta: bridge.OpenAIChunkDelta{Role: "assistant"}},
				},
			})
		}

		// If tools were present, text was buffered; emit clean text + tool_calls now
		if !streamedAnyText && res.Text != "" {
			_ = emitChunk(bridge.OpenAIChunk{
				ID:      reqID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   res.Model,
				Choices: []bridge.OpenAIChunkChoice{
					{Index: 0, Delta: bridge.OpenAIChunkDelta{Content: res.Text}},
				},
			})
		}
		if len(res.ToolCalls) > 0 {
			_ = emitChunk(bridge.OpenAIChunk{
				ID:      reqID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   res.Model,
				Choices: []bridge.OpenAIChunkChoice{
					{Index: 0, Delta: bridge.OpenAIChunkDelta{ToolCalls: res.ToolCalls}},
				},
			})
		}

		finishReason := res.FinishReason
		if finishReason == "" {
			finishReason = "stop"
		}
		_ = emitChunk(bridge.OpenAIChunk{
			ID:      reqID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   res.Model,
			Choices: []bridge.OpenAIChunkChoice{
				{Index: 0, Delta: bridge.OpenAIChunkDelta{}, FinishReason: &finishReason},
			},
		})

		if includeUsage {
			u := res.Usage
			_ = emitChunk(bridge.OpenAIChunk{
				ID:      reqID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   res.Model,
				Choices: []bridge.OpenAIChunkChoice{},
				Usage:   &u,
			})
		}

		_ = p.emitStreamChunk(streamID, []byte("data: [DONE]\n\n"))
		_ = p.closeStream(streamID, nil)
	}()

	return rpcExecutorStreamResponse{
		Headers: sseHeaders,
	}, nil
}

func buildBufferedSSEChunks(reqID string, created int64, res *bridge.ExecutionResult, includeUsage bool) []pluginapi.ExecutorStreamChunk {
	var chunks []pluginapi.ExecutorStreamChunk
	add := func(chunk bridge.OpenAIChunk) {
		chunks = append(chunks, pluginapi.ExecutorStreamChunk{
			Payload: bridge.FormatOpenAISSE(chunk),
		})
	}
	add(bridge.OpenAIChunk{
		ID:      reqID,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   res.Model,
		Choices: []bridge.OpenAIChunkChoice{
			{Index: 0, Delta: bridge.OpenAIChunkDelta{Role: "assistant"}},
		},
	})
	if res.Text != "" {
		add(bridge.OpenAIChunk{
			ID:      reqID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   res.Model,
			Choices: []bridge.OpenAIChunkChoice{
				{Index: 0, Delta: bridge.OpenAIChunkDelta{Content: res.Text}},
			},
		})
	}
	if len(res.ToolCalls) > 0 {
		add(bridge.OpenAIChunk{
			ID:      reqID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   res.Model,
			Choices: []bridge.OpenAIChunkChoice{
				{Index: 0, Delta: bridge.OpenAIChunkDelta{ToolCalls: res.ToolCalls}},
			},
		})
	}
	fr := res.FinishReason
	if fr == "" {
		fr = "stop"
	}
	add(bridge.OpenAIChunk{
		ID:      reqID,
		Object:  "chat.completion.chunk",
		Created: created,
		Model:   res.Model,
		Choices: []bridge.OpenAIChunkChoice{
			{Index: 0, Delta: bridge.OpenAIChunkDelta{}, FinishReason: &fr},
		},
	})
	if includeUsage {
		u := res.Usage
		add(bridge.OpenAIChunk{
			ID:      reqID,
			Object:  "chat.completion.chunk",
			Created: created,
			Model:   res.Model,
			Choices: []bridge.OpenAIChunkChoice{},
			Usage:   &u,
		})
	}
	chunks = append(chunks, pluginapi.ExecutorStreamChunk{Payload: []byte("data: [DONE]\n\n")})
	return chunks
}

func (p *Plugin) emitStreamChunk(streamID string, payload []byte) error {
	_, err := p.callHost(pluginabi.MethodHostStreamEmit, map[string]any{
		"stream_id": streamID,
		"payload":   payload,
	})
	return err
}

func newUpstreamPluginError(statusCode int, message string) *pluginabi.Error {
	switch statusCode {
	case http.StatusTooManyRequests:
		return &pluginabi.Error{
			Code:              "rate_limit_exceeded",
			Message:           message,
			Retryable:         true,
			HTTPStatus:        statusCode,
			RetryAfterSeconds: 120,
		}
	case http.StatusRequestEntityTooLarge:
		return &pluginabi.Error{
			Code:       "payload_too_large",
			Message:    message,
			HTTPStatus: statusCode,
		}
	case http.StatusUnauthorized:
		return &pluginabi.Error{
			Code:       "authentication_error",
			Message:    message,
			HTTPStatus: statusCode,
		}
	case http.StatusForbidden:
		return &pluginabi.Error{
			Code:       "permission_denied",
			Message:    message,
			HTTPStatus: statusCode,
		}
	default:
		return pluginabi.NewError("upstream_error", message, statusCode)
	}
}

func (p *Plugin) closeStream(streamID string, streamErr *pluginabi.Error) error {
	req := map[string]any{
		"stream_id": streamID,
	}
	if streamErr != nil {
		req["error"] = streamErr.Message
		req["error_detail"] = streamErr
	}
	_, err := p.callHost(pluginabi.MethodHostStreamClose, req)
	return err
}

func (p *Plugin) handleExecutorCountTokens(raw []byte) (any, error) {
	var req rpcExecutorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	tokens := bridge.EstimateTokens(string(req.Payload))
	respPayload, _ := json.Marshal(map[string]any{
		"total_tokens": tokens,
		"input_tokens": tokens,
		"usage": map[string]any{
			"prompt_tokens": tokens,
			"total_tokens":  tokens,
		},
	})
	return pluginapi.ExecutorResponse{
		Payload: respPayload,
		Headers: http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

func (p *Plugin) handleExecutorHTTPRequest(raw []byte) (any, error) {
	return nil, pluginabi.NewError("unsupported_operation", "raw executor HTTP passthrough is not used by chatgpt-bridge", http.StatusNotImplemented)
}
