// Package ai 实现 GUI 内置本地 AI 的模型接入层：把 OpenAI 兼容 / Anthropic /
// Gemini 三种协议适配成统一的流式对话接口，供 guiweb 侧的 agent 装配。
//
// 红线：本包不 import wails、无包级 init 副作用，只被 GUI 分支装配（MCP
// 模式不启动 AI）。HTTP 一律标准库 net/http，SSE 自解析，零新依赖。
//
// 统一模型（types.go）：Message/ToolCall/Tool 是协议无关的规范形态，三个
// 适配器负责与各家报文互转；流式增量用 StreamDelta 上抛，聚合后的完整
// assistant 消息由适配器返回。finish 原因统一成 stop / tool_calls / length。
package ai

import (
	"encoding/json"
	"fmt"
	"strings"

	"todo-mcp/app/store"
)

// 消息角色（与 store 的 AIRole* 同文案同口径，独立声明避免包依赖倒挂）。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// finish 原因的统一取值。
const (
	FinishStop      = "stop"       // 正常结束
	FinishToolCalls = "tool_calls" // 模型请求调用工具
	FinishLength    = "length"     // 达到 token 上限被截断
)

// Tool 是暴露给模型的工具定义（InputSchema 为 JSON Schema 对象）。
type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// ToolCall 是模型发起的一次工具调用。Arguments 是参数 JSON 字符串
// （三家协议的线上形态都是字符串或对象，统一转成字符串传递）。
type ToolCall struct {
	ID        string // Gemini 无调用 id，由适配器合成 call_1/call_2…
	Name      string
	Arguments string
}

// MessageImage 是用户消息里的一张图片（多模态输入，2026-12-15）。Data 是
// 原始字节，由各适配器按协议要求转 base64；Mime 为 image/png 等。
type MessageImage struct {
	MIME string
	Data []byte
}

// Message 是统一对话消息。按角色各取所需：assistant 可带 ToolCalls；
// tool 带 ToolCallID（对应哪次调用）与 ToolName；user 可带 Images（多模态
// 图片输入，适配器转成各家协议的内容块/part）。
type Message struct {
	Role       string
	Content    string
	Images     []MessageImage
	ToolCalls  []ToolCall
	ToolCallID string
	ToolName   string
}

// StreamDelta 是流式增量。Text / Reasoning / ToolCall 三者按增量互斥；
// Reasoning 是推理模型的思考流（DeepSeek reasoning_content / Anthropic
// thinking / Gemini thought 同概念）——只透给前端做「思考中」展示，不落库
// 不回放。ToolCall 分片按 Index 聚合（ID/Name 只在首片出现，Arguments 是
// 参数 JSON 的增量片段）。
type StreamDelta struct {
	Text      string
	Reasoning string
	ToolCall  *ToolCallDelta
}

// ToolCallDelta 是一次工具调用的流式分片。
type ToolCallDelta struct {
	Index     int
	ID        string
	Name      string
	Arguments string
}

// ChatRequest 是一次对话请求。System 为空则不发系统提示；Messages 按
// 时间正序（含历史轮次）；Tools 为空则不声明工具。
type ChatRequest struct {
	System   string
	Messages []Message
	Tools    []Tool
}

// ProviderConfig 是模型接入配置（与 store.AIConfig 字段同口径，解耦存储）。
type ProviderConfig struct {
	Protocol   string // store.AIProtocol* 之一
	BaseURL    string // 空 = 用协议默认端点
	APIKey     string
	Model      string
	ParamsJSON string // 可选 {"temperature":0.7,"max_tokens":4096}
}

// ConfigFromStore 把 store.AIConfig 转为 ProviderConfig（字段同口径直转），
// 供桌面（guiweb）与移动端（mobile）共用，避免两处重复抄字段映射。
func ConfigFromStore(c *store.AIConfig) ProviderConfig {
	if c == nil {
		return ProviderConfig{}
	}
	return ProviderConfig{
		Protocol:   c.Protocol,
		BaseURL:    c.BaseURL,
		APIKey:     c.APIKey,
		Model:      c.Model,
		ParamsJSON: c.ParamsJSON,
	}
}

// NewProvider 按配置构造协议适配器。配置不完整（协议未知/模型为空）报错；
// HTTP 层面的配置问题（key 错、地址不可达）推迟到实际请求时暴露。
func NewProvider(cfg ProviderConfig) (Provider, error) {
	switch cfg.Protocol {
	case store.AIProtocolOpenAI:
		return newOpenAIProvider(cfg)
	case store.AIProtocolAnthropic:
		return newAnthropicProvider(cfg)
	case store.AIProtocolGemini:
		return newGeminiProvider(cfg)
	case "":
		return nil, fmt.Errorf("AI 协议未配置")
	default:
		return nil, fmt.Errorf("不支持的 AI 协议: %s", cfg.Protocol)
	}
}

// providerParams 是 ParamsJSON 解析结果（缺省零值，协议适配器各自兜底）。
type providerParams struct {
	Temperature *float64
	MaxTokens   int
}

func parseParams(raw string) (providerParams, error) {
	var p providerParams
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return p, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return p, fmt.Errorf("解析 AI 扩展参数失败: %w", err)
	}
	if v, ok := m["temperature"].(float64); ok {
		p.Temperature = &v
	}
	if v, ok := m["max_tokens"].(float64); ok && v > 0 {
		p.MaxTokens = int(v)
	}
	return p, nil
}

// normalizeBase 去掉 base_url 末尾的 /（拼接端点路径用）。
func normalizeBase(base string) string {
	return strings.TrimRight(strings.TrimSpace(base), "/")
}
