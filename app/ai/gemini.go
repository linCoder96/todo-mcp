// Gemini 原生协议适配器（models/:streamGenerateContent?alt=sse）。与另两家
// 的主要差异：角色是 user/model；system 走 systemInstruction；工具结果以
// functionResponse 内容块回传且必须是 JSON 对象；functionCall 没有调用 id，
// 由适配器按顺序合成 call_1/call_2…。
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const geminiDefaultBase = "https://generativelanguage.googleapis.com"

type geminiProvider struct {
	base   string
	key    string
	model  string
	params providerParams
}

func newGeminiProvider(cfg ProviderConfig) (*geminiProvider, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("Gemini 端点缺少模型名")
	}
	params, err := parseParams(cfg.ParamsJSON)
	if err != nil {
		return nil, err
	}
	base := normalizeBase(cfg.BaseURL)
	if base == "" {
		base = geminiDefaultBase
	}
	return &geminiProvider{base: base, key: cfg.APIKey, model: cfg.Model, params: params}, nil
}

func (p *geminiProvider) Protocol() string { return "gemini" }

// --- 请求 wire ---

type geminiFunctionCallWire struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type geminiFunctionResponseWire struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"` // 必须是 JSON 对象
}

// geminiInlineWire 是内联二进制 part（多模态图片输入）。
type geminiInlineWire struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"` // base64
}

type geminiPartWire struct {
	Text             string                      `json:"text,omitempty"`
	FunctionCall     *geminiFunctionCallWire     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponseWire `json:"functionResponse,omitempty"`
	InlineData       *geminiInlineWire           `json:"inlineData,omitempty"`
}

type geminiContentWire struct {
	Role  string           `json:"role,omitempty"` // user | model
	Parts []geminiPartWire `json:"parts"`
}

type geminiFunctionDeclarationWire struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type geminiRequestWire struct {
	SystemInstruction *geminiContentWire  `json:"systemInstruction,omitempty"`
	Contents          []geminiContentWire `json:"contents"`
	Tools             []map[string]any    `json:"tools,omitempty"`
	GenerationConfig  map[string]any      `json:"generationConfig,omitempty"`
}

// toGeminiContents 把统一消息转成 Gemini contents：连续的 tool 结果合并进
// 同一条 user 消息（多个 functionResponse 块）。
func toGeminiContents(req ChatRequest) ([]geminiContentWire, error) {
	var out []geminiContentWire
	appendParts := func(role string, parts ...geminiPartWire) {
		if len(out) > 0 && out[len(out)-1].Role == role {
			out[len(out)-1].Parts = append(out[len(out)-1].Parts, parts...)
			return
		}
		out = append(out, geminiContentWire{Role: role, Parts: parts})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case RoleUser:
			// 图片 part 在前、文本 part 在后；无图退化为纯文本 part。
			for _, img := range m.Images {
				appendParts("user", geminiPartWire{InlineData: &geminiInlineWire{
					MimeType: img.MIME,
					Data:     base64.StdEncoding.EncodeToString(img.Data),
				}})
			}
			if m.Content != "" || len(m.Images) == 0 {
				appendParts("user", geminiPartWire{Text: m.Content})
			}
		case RoleAssistant:
			var parts []geminiPartWire
			if m.Content != "" {
				parts = append(parts, geminiPartWire{Text: m.Content})
			}
			for _, c := range m.ToolCalls {
				parts = append(parts, geminiPartWire{FunctionCall: &geminiFunctionCallWire{
					Name: c.Name, Args: json.RawMessage(geminiArgsOrObject(c.Arguments)),
				}})
			}
			if len(parts) > 0 {
				appendParts("model", parts...)
			}
		case RoleTool:
			response, err := geminiResponseObject(m.Content)
			if err != nil {
				return nil, err
			}
			appendParts("user", geminiPartWire{FunctionResponse: &geminiFunctionResponseWire{
				Name: m.ToolName, Response: response,
			}})
		}
	}
	return out, nil
}

// geminiArgsOrObject 保证 functionCall.args 恒为合法 JSON（对象）。
func geminiArgsOrObject(args string) string {
	args = strings.TrimSpace(args)
	if args == "" {
		return "{}"
	}
	return args
}

// geminiResponseObject 把工具结果字符串转成 functionResponse 要求的对象：
// 结果本身是 JSON 对象则原样用，否则包一层 {"result": 原文}。
func geminiResponseObject(content string) (map[string]any, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return map[string]any{"result": ""}, nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(content), &obj); err == nil {
		return obj, nil
	}
	return map[string]any{"result": content}, nil
}

// --- 响应 wire（每条 data 是一个 GenerateContentResponse 切片）---

type geminiChunkWire struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text         string                  `json:"text"`
				Thought      bool                    `json:"thought"` // 思考摘要流（thought=true 的 part）
				FunctionCall *geminiFunctionCallWire `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// StreamChat 实现 Provider。
func (p *geminiProvider) StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta) error) (Message, string, error) {
	if onDelta == nil {
		onDelta = func(StreamDelta) error { return nil }
	}
	contents, err := toGeminiContents(req)
	if err != nil {
		return Message{}, "", err
	}
	wire := geminiRequestWire{Contents: contents}
	if req.System != "" {
		wire.SystemInstruction = &geminiContentWire{
			Parts: []geminiPartWire{{Text: req.System}},
		}
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			decl := map[string]any{"name": t.Name, "parameters": schemaOrEmptyObject(t.InputSchema)}
			if t.Description != "" {
				decl["description"] = t.Description
			}
			decls = append(decls, decl)
		}
		wire.Tools = []map[string]any{{"functionDeclarations": decls}}
	}
	genConfig := map[string]any{}
	if p.params.Temperature != nil {
		genConfig["temperature"] = *p.params.Temperature
	}
	if p.params.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = p.params.MaxTokens
	}
	if len(genConfig) > 0 {
		wire.GenerationConfig = genConfig
	}

	url := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", p.base, p.model)
	resp, err := postSSE(ctx, url, map[string]string{"x-goog-api-key": p.key}, wire)
	if err != nil {
		return Message{}, "", err
	}
	defer resp.Body.Close()

	var content strings.Builder
	var calls []ToolCall
	toolFinish := false
	finish := FinishStop

	handle := func(ev sseEvent) error {
		var chunk geminiChunkWire
		if err := decodeJSONData(ev, &chunk); err != nil {
			return err
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return fmt.Errorf("Gemini 流式错误: %s", chunk.Error.Message)
		}
		for _, cand := range chunk.Candidates {
			for _, part := range cand.Content.Parts {
				switch {
				case part.FunctionCall != nil:
					id := fmt.Sprintf("call_%d", len(calls)+1) // Gemini 无调用 id，按出现顺序合成
					call := ToolCall{
						ID:        id,
						Name:      part.FunctionCall.Name,
						Arguments: geminiArgsOrObject(string(part.FunctionCall.Args)),
					}
					calls = append(calls, call)
					toolFinish = true
					if err := onDelta(StreamDelta{ToolCall: &ToolCallDelta{
						Index: len(calls) - 1, ID: id,
						Name: call.Name, Arguments: call.Arguments,
					}}); err != nil {
						return err
					}
				case part.Thought && part.Text != "":
					if err := onDelta(StreamDelta{Reasoning: part.Text}); err != nil {
						return err
					}
				case part.Text != "":
					content.WriteString(part.Text)
					if err := onDelta(StreamDelta{Text: part.Text}); err != nil {
						return err
					}
				}
			}
			switch cand.FinishReason {
			case "MAX_TOKENS":
				finish = FinishLength
			case "STOP", "END_OF_SENTENCE", "":
				if !toolFinish {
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
	msg.ToolCalls = calls
	if toolFinish && finish == FinishStop {
		finish = FinishToolCalls
	}
	return msg, finish, nil
}
