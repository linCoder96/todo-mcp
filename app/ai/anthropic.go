// Anthropic 原生协议适配器（/v1/messages 流式）。与 OpenAI 系的主要差异：
// system 是请求顶层字段；max_tokens 必填；工具结果（tool_result）作为 user
// 消息里的内容块回传；SSE 用 event: 名区分事件类型。
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	anthropicDefaultBase  = "https://api.anthropic.com"
	anthropicMaxTokensCap = 4096 // 未配置 max_tokens 时的默认输出上限
)

type anthropicProvider struct {
	base   string
	key    string
	model  string
	params providerParams
}

func newAnthropicProvider(cfg ProviderConfig) (*anthropicProvider, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("Anthropic 端点缺少模型名")
	}
	params, err := parseParams(cfg.ParamsJSON)
	if err != nil {
		return nil, err
	}
	base := normalizeBase(cfg.BaseURL)
	if base == "" {
		base = anthropicDefaultBase
	}
	return &anthropicProvider{base: base, key: cfg.APIKey, model: cfg.Model, params: params}, nil
}

func (p *anthropicProvider) Protocol() string { return "anthropic" }

// --- 请求 wire ---

type anthropicImageSourceWire struct {
	Type      string `json:"type"`       // 恒为 base64
	MediaType string `json:"media_type"` // image/png 等
	Data      string `json:"data"`       // base64
}

type anthropicBlockWire struct {
	Type string `json:"type"` // text | tool_use | tool_result | image
	Text string `json:"text,omitempty"`
	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	// image
	Source *anthropicImageSourceWire `json:"source,omitempty"`
}

type anthropicMessageWire struct {
	Role    string               `json:"role"` // user | assistant
	Content []anthropicBlockWire `json:"content"`
}

type anthropicToolWire struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicRequestWire struct {
	Model       string                 `json:"model"`
	MaxTokens   int                    `json:"max_tokens"`
	System      string                 `json:"system,omitempty"`
	Messages    []anthropicMessageWire `json:"messages"`
	Tools       []anthropicToolWire    `json:"tools,omitempty"`
	Stream      bool                   `json:"stream"`
	Temperature *float64               `json:"temperature,omitempty"`
}

// toAnthropicMessages 把统一消息转成 Anthropic 形态：连续的 tool 结果合并
// 进同一条 user 消息（tool_result 块），符合「user/assistant 严格交替」约束。
func toAnthropicMessages(req ChatRequest) []anthropicMessageWire {
	var out []anthropicMessageWire
	appendBlocks := func(role string, blocks ...anthropicBlockWire) {
		// 与上一条同角色则并入（tool 结果组）
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Content = append(out[len(out)-1].Content, blocks...)
			return
		}
		out = append(out, anthropicMessageWire{Role: role, Content: blocks})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			// 图片块在前、文本块在后（多模态惯例；无图退化为纯 text 块）
			for _, img := range m.Images {
				appendBlocks("user", anthropicBlockWire{
					Type: "image",
					Source: &anthropicImageSourceWire{
						Type: "base64", MediaType: img.MIME,
						Data: base64.StdEncoding.EncodeToString(img.Data),
					},
				})
			}
			if m.Content != "" || len(m.Images) == 0 {
				appendBlocks("user", anthropicBlockWire{Type: "text", Text: m.Content})
			}
		case RoleAssistant:
			var blocks []anthropicBlockWire
			if m.Content != "" {
				blocks = append(blocks, anthropicBlockWire{Type: "text", Text: m.Content})
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, anthropicBlockWire{
					Type: "tool_use", ID: c.ID, Name: c.Name,
					Input: json.RawMessage(argsOrEmptyObject(c.Arguments)),
				})
			}
			if len(blocks) > 0 {
				appendBlocks("assistant", blocks...)
			}
		case RoleTool:
			appendBlocks("user", anthropicBlockWire{
				Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content,
			})
		}
	}
	return out
}

// argsOrEmptyObject 保证 tool_use 的 input 恒为合法 JSON 对象（Anthropic
// 校验 input 必须是 object；模型偶发给空参数）。
func argsOrEmptyObject(args string) string {
	args = strings.TrimSpace(args)
	if args == "" {
		return "{}"
	}
	return args
}

// --- 响应 wire（SSE 事件负载）---

type anthropicEventWire struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"` // 扩展思考流（thinking_delta）
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// StreamChat 实现 Provider。
func (p *anthropicProvider) StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta) error) (Message, string, error) {
	if onDelta == nil {
		onDelta = func(StreamDelta) error { return nil }
	}
	maxTokens := p.params.MaxTokens
	if maxTokens <= 0 {
		maxTokens = anthropicMaxTokensCap
	}
	wire := anthropicRequestWire{
		Model: p.model, MaxTokens: maxTokens, Stream: true,
		System: req.System, Messages: toAnthropicMessages(req),
		Temperature: p.params.Temperature,
	}
	for _, t := range req.Tools {
		wire.Tools = append(wire.Tools, anthropicToolWire{
			Name: t.Name, Description: t.Description,
			InputSchema: schemaOrEmptyObject(t.InputSchema),
		})
	}

	resp, err := postSSE(ctx, p.base+"/v1/messages", map[string]string{
		"x-api-key":         p.key,
		"anthropic-version": "2023-06-01",
	}, wire)
	if err != nil {
		return Message{}, "", err
	}
	defer resp.Body.Close()

	var content strings.Builder
	// toolBlocks：content_block_start 声明的 tool_use 块（index → 调用），
	// 后续 input_json_delta 按 index 追加参数片段。
	toolIdx := map[int]int{} // SSE block index → calls 里的下标
	var calls []ToolCall
	finish := FinishStop

	handle := func(ev sseEvent) error {
		if ev.Event == "ping" {
			return nil
		}
		var e anthropicEventWire
		if err := decodeJSONData(ev, &e); err != nil {
			return err
		}
		if e.Error != nil && e.Error.Message != "" {
			return fmt.Errorf("Anthropic 流式错误: %s", e.Error.Message)
		}
		switch e.Type {
		case "content_block_start":
			if e.ContentBlock != nil && e.ContentBlock.Type == "tool_use" {
				toolIdx[e.Index] = len(calls)
				calls = append(calls, ToolCall{ID: e.ContentBlock.ID, Name: e.ContentBlock.Name})
				if err := onDelta(StreamDelta{ToolCall: &ToolCallDelta{
					Index: len(calls) - 1, ID: e.ContentBlock.ID, Name: e.ContentBlock.Name,
				}}); err != nil {
					return err
				}
			}
		case "content_block_delta":
			if e.Delta == nil {
				return nil
			}
			switch e.Delta.Type {
			case "text_delta":
				if e.Delta.Text != "" {
					content.WriteString(e.Delta.Text)
					if err := onDelta(StreamDelta{Text: e.Delta.Text}); err != nil {
						return err
					}
				}
			case "thinking_delta":
				if e.Delta.Thinking != "" {
					if err := onDelta(StreamDelta{Reasoning: e.Delta.Thinking}); err != nil {
						return err
					}
				}
			case "input_json_delta":
				if i, ok := toolIdx[e.Index]; ok {
					calls[i].Arguments += e.Delta.PartialJSON
				}
			}
		case "message_delta":
			if e.Delta != nil && e.Delta.StopReason != "" {
				switch e.Delta.StopReason {
				case "tool_use":
					finish = FinishToolCalls
				case "max_tokens":
					finish = FinishLength
				default:
					finish = FinishStop
				}
			}
		}
		return nil
	}
	if err := scanSSE(resp.Body, handle); err != nil {
		return Message{}, "", err
	}

	msg := Message{Role: RoleAssistant, Content: content.String()}
	for i := range calls {
		if calls[i].Arguments == "" {
			calls[i].Arguments = "{}"
		}
	}
	msg.ToolCalls = calls
	return msg, finish, nil
}
