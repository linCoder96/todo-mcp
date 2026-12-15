// OpenAI 兼容协议适配器（/chat/completions 流式）：同时覆盖 DeepSeek、
// 通义、Kimi、Moonshot 及 Ollama/LM Studio 等本地推理的 OpenAI 兼容端点。
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const openaiDefaultBase = "https://api.openai.com/v1"

type openaiProvider struct {
	base   string // 形如 https://api.openai.com/v1（含版本段，拼 /chat/completions）
	key    string // 兼容端点大多要 key，但 Ollama 等本地端点可空（空则不带 Authorization）
	model  string
	params providerParams
}

func newOpenAIProvider(cfg ProviderConfig) (*openaiProvider, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("OpenAI 兼容端点缺少模型名")
	}
	params, err := parseParams(cfg.ParamsJSON)
	if err != nil {
		return nil, err
	}
	base := normalizeBase(cfg.BaseURL)
	if base == "" {
		base = openaiDefaultBase
	}
	return &openaiProvider{base: base, key: cfg.APIKey, model: cfg.Model, params: params}, nil
}

func (p *openaiProvider) Protocol() string { return "openai" }

// --- 请求 wire ---

type openaiToolCallWire struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // 恒为 "function"
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openaiMessageWire struct {
	Role       string               `json:"role"`
	Content    any                  `json:"content,omitempty"` // string、多模态 parts 数组，或 assistant 纯工具调用消息的 nil/缺省
	ToolCalls  []openaiToolCallWire `json:"tool_calls,omitempty"`
	ToolCallID string               `json:"tool_call_id,omitempty"`
}

// openaiContentPartWire 是多模态 content 数组的一项：文本或图片
// （data URL 形式的 image_url）。
type openaiContentPartWire struct {
	Type     string `json:"type"` // text | image_url
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"` // data:<mime>;base64,<b64>
	} `json:"image_url,omitempty"`
}

type openaiToolWire struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type openaiRequestWire struct {
	Model       string              `json:"model"`
	Stream      bool                `json:"stream"`
	Messages    []openaiMessageWire `json:"messages"`
	Tools       []openaiToolWire    `json:"tools,omitempty"`
	Temperature *float64            `json:"temperature,omitempty"`
	MaxTokens   int                 `json:"max_tokens,omitempty"`
}

func toOpenAIRequest(req ChatRequest, p *openaiProvider) openaiRequestWire {
	wire := openaiRequestWire{
		Model: p.model, Stream: true,
		Temperature: p.params.Temperature, MaxTokens: p.params.MaxTokens,
	}
	if req.System != "" {
		sys := req.System
		wire.Messages = append(wire.Messages, openaiMessageWire{Role: "system", Content: &sys})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			wire.Messages = append(wire.Messages, openaiMessageWire{Role: "user", Content: openaiUserContent(m)})
		case RoleAssistant:
			msg := openaiMessageWire{Role: "assistant"}
			if m.Content != "" {
				msg.Content = m.Content
			}
			for _, c := range m.ToolCalls {
				var tc openaiToolCallWire
				tc.ID, tc.Type = c.ID, "function"
				tc.Function.Name, tc.Function.Arguments = c.Name, c.Arguments
				msg.ToolCalls = append(msg.ToolCalls, tc)
			}
			wire.Messages = append(wire.Messages, msg)
		case RoleTool:
			wire.Messages = append(wire.Messages, openaiMessageWire{
				Role: "tool", Content: m.Content, ToolCallID: m.ToolCallID,
			})
		}
	}
	for _, t := range req.Tools {
		var wt openaiToolWire
		wt.Type = "function"
		wt.Function.Name = t.Name
		wt.Function.Description = t.Description
		wt.Function.Parameters = schemaOrEmptyObject(t.InputSchema)
		wire.Tools = append(wire.Tools, wt)
	}
	return wire
}

// --- 响应 wire ---

type openaiChunkWire struct {
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
			// ReasoningContent 是 DeepSeek 系推理模型的思考流（Magpie 等
			// 网关透传该字段）；只透传展示，不进聚合消息。
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// StreamChat 实现 Provider。
func (p *openaiProvider) StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta) error) (Message, string, error) {
	if onDelta == nil {
		onDelta = func(StreamDelta) error { return nil }
	}
	resp, err := postSSE(ctx, p.base+"/chat/completions", p.headers(), toOpenAIRequest(req, p))
	if err != nil {
		return Message{}, "", err
	}
	defer resp.Body.Close()

	var content strings.Builder
	calls := &toolCallBuilder{calls: map[int]*ToolCall{}}
	finish := FinishStop

	handle := func(ev sseEvent) error {
		if ev.Data == "[DONE]" {
			return nil
		}
		var chunk openaiChunkWire
		if err := decodeJSONData(ev, &chunk); err != nil {
			return err
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return fmt.Errorf("OpenAI 兼容端点流式错误: %s", chunk.Error.Message)
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.ReasoningContent != "" {
				if err := onDelta(StreamDelta{Reasoning: choice.Delta.ReasoningContent}); err != nil {
					return err
				}
			}
			if choice.Delta.Content != "" {
				content.WriteString(choice.Delta.Content)
				if err := onDelta(StreamDelta{Text: choice.Delta.Content}); err != nil {
					return err
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				calls.start(tc.Index, tc.ID, tc.Function.Name)
				calls.appendArgs(tc.Index, tc.Function.Arguments)
				if tc.Function.Name != "" {
					if err := onDelta(StreamDelta{ToolCall: &ToolCallDelta{
						Index: tc.Index, ID: tc.ID, Name: tc.Function.Name,
					}}); err != nil {
						return err
					}
				}
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finish = mapOpenAIFinish(*choice.FinishReason)
			}
		}
		return nil
	}
	if err := scanSSE(resp.Body, handle); err != nil {
		return Message{}, "", err
	}

	msg := Message{Role: RoleAssistant, Content: content.String()}
	if aggregated := calls.result(); len(aggregated) > 0 {
		msg.ToolCalls = aggregated
		if finish == FinishStop {
			finish = FinishToolCalls
		}
	}
	return msg, finish, nil
}

// openaiUserContent 构造 user 消息的 content：纯文本返回 string；带图片时
// 返回多模态 parts 数组（[{type:"text"},{type:"image_url",data URL}]）。
func openaiUserContent(m Message) any {
	if len(m.Images) == 0 {
		return m.Content
	}
	parts := make([]openaiContentPartWire, 0, len(m.Images)+1)
	if m.Content != "" {
		parts = append(parts, openaiContentPartWire{Type: "text", Text: m.Content})
	}
	for _, img := range m.Images {
		parts = append(parts, openaiContentPartWire{
			Type: "image_url",
			ImageURL: &struct {
				URL string `json:"url"`
			}{URL: "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data)},
		})
	}
	return parts
}

func (p *openaiProvider) headers() map[string]string {
	if p.key == "" {
		return nil // Ollama 等本地端点无需鉴权
	}
	return map[string]string{"Authorization": "Bearer " + p.key}
}

func mapOpenAIFinish(reason string) string {
	switch reason {
	case "tool_calls", "function_call":
		return FinishToolCalls
	case "length":
		return FinishLength
	default:
		return FinishStop
	}
}

// schemaOrEmptyObject 兜底工具参数 schema：个别兼容端点对缺 parameters 的
// function 定义直接报 400，这里保证恒为合法 JSON 对象。
func schemaOrEmptyObject(schema []byte) json.RawMessage {
	if len(schema) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return schema
}
