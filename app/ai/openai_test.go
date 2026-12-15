// OpenAI 兼容适配器测试：httptest 假端点回放 SSE fixture，校验请求 wire
// 形态与流式聚合结果，不访问真实服务。
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIStreamText(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"你好"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"，世界"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, err := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv.URL, APIKey: "sk-test", Model: "deepseek-chat"})
	if err != nil {
		t.Fatalf("构造 provider 失败: %v", err)
	}
	var deltas []StreamDelta
	msg, finish, err := p.StreamChat(context.Background(), ChatRequest{
		System:   "你是待办助手",
		Messages: []Message{{Role: RoleUser, Content: "打个招呼"}},
	}, func(d StreamDelta) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if msg.Content != "你好，世界" || msg.Role != RoleAssistant {
		t.Fatalf("聚合文本不对: %+v", msg)
	}
	if finish != FinishStop || len(deltas) != 2 || deltas[0].Text != "你好" {
		t.Fatalf("finish/deltas 不对: finish=%s deltas=%+v", finish, deltas)
	}
	if gotPath != "/chat/completions" || gotAuth != "Bearer sk-test" {
		t.Fatalf("路径/鉴权头不对: %s %s", gotPath, gotAuth)
	}
	// system 提示在最前、stream 开启
	msgs := gotBody["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "打个招呼" {
		t.Fatalf("请求消息序列不对: %+v", msgs)
	}
	if gotBody["stream"] != true || gotBody["model"] != "deepseek-chat" {
		t.Fatalf("stream/model 不对: %+v", gotBody)
	}
}

func TestOpenAIStreamToolCalls(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"list_tasks","arguments":""}}]}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"status\":0}"}}]}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv.URL, Model: "m"})
	req := ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "看看待办"}},
		Tools: []Tool{{
			Name: "list_tasks", Description: "查询任务",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"status":{"type":"integer"}}}`),
		}},
	}
	msg, finish, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if finish != FinishToolCalls || len(msg.ToolCalls) != 1 {
		t.Fatalf("finish/调用数不对: finish=%s %+v", finish, msg)
	}
	call := msg.ToolCalls[0]
	if call.ID != "call_1" || call.Name != "list_tasks" || call.Arguments != `{"status":0}` {
		t.Fatalf("调用聚合不对: %+v", call)
	}
	// 工具定义的 wire 形态：type=function + parameters
	tools := gotBody["tools"].([]any)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "list_tasks" || fn["parameters"] == nil {
		t.Fatalf("工具 wire 不对: %+v", fn)
	}

	// 历史里的 assistant 工具调用与 tool 结果要原样回传（多轮回路的关键）
	req.Messages = append(req.Messages,
		Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_1", Name: "list_tasks", Arguments: `{"status":0}`}}},
		Message{Role: RoleTool, Content: `{"tasks":[]}`, ToolCallID: "call_1"},
	)
	if _, _, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil }); err != nil {
		t.Fatalf("多轮回放失败: %v", err)
	}
	msgs := gotBody["messages"].([]any)
	// 本请求无 System，序列为 [user, assistant(tool_calls), tool]
	assistant := msgs[1].(map[string]any)
	if assistant["role"] != "assistant" || assistant["tool_calls"] == nil {
		t.Fatalf("assistant 工具调用回传不对: %+v", assistant)
	}
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" || toolMsg["content"] != `{"tasks":[]}` {
		t.Fatalf("tool 结果回传不对: %+v", toolMsg)
	}
}

func TestOpenAIErrorPaths(t *testing.T) {
	// HTTP 401 + error.message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Incorrect API key"}}`)
	}))
	p, _ := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv.URL, Model: "m"})
	_, _, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "Incorrect API key") {
		t.Fatalf("401 应带出 error.message: %v", err)
	}
	srv.Close()

	// 流中 error 事件
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"error":{"message":"配额不足"}}`+"\n\n")
	}))
	defer srv2.Close()
	p2, _ := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv2.URL, Model: "m"})
	if _, _, err := p2.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil }); err == nil || !strings.Contains(err.Error(), "配额不足") {
		t.Fatalf("流中错误应上抛: %v", err)
	}
}

// NewProvider 协议选择与配置校验。
func TestNewProviderValidation(t *testing.T) {
	if _, err := NewProvider(ProviderConfig{Protocol: "coze"}); err == nil {
		t.Fatalf("未知协议应报错")
	}
	if _, err := NewProvider(ProviderConfig{Protocol: "openai"}); err == nil {
		t.Fatalf("缺模型名应报错")
	}
	// 空 base_url 用默认端点（探测不到网络，只验证构造成功）
	for _, proto := range []string{"openai", "anthropic", "gemini"} {
		if _, err := NewProvider(ProviderConfig{Protocol: proto, Model: "m", APIKey: "k"}); err != nil {
			t.Fatalf("%s 默认端点构造失败: %v", proto, err)
		}
	}
}

func TestOpenAIStreamReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"思考中"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"…"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"答案"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv.URL, Model: "m"})
	var deltas []StreamDelta
	msg, _, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}},
		func(d StreamDelta) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if len(deltas) != 3 || deltas[0].Reasoning != "思考中" || deltas[1].Reasoning != "…" || deltas[2].Text != "答案" {
		t.Fatalf("推理/文本增量不对: %+v", deltas)
	}
	if msg.Content != "答案" || strings.Contains(msg.Content, "思考") {
		t.Fatalf("聚合消息不应混入推理流: %+v", msg)
	}
}

// TestOpenAIUserImages：带图片的 user 消息发成多模态 parts 数组
// （text part + image_url data URL），纯文本仍发 string。
func TestOpenAIUserImages(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "openai", BaseURL: srv.URL, Model: "m"})
	img := []byte{0x89, 0x50, 0x4E, 0x47} // PNG 魔数前缀（wire 只看 base64 透传）
	req := ChatRequest{Messages: []Message{{
		Role: RoleUser, Content: "这张图是什么",
		Images: []MessageImage{{MIME: "image/png", Data: img}},
	}}}
	if _, _, err := p.StreamChat(context.Background(), req, nil); err != nil {
		t.Fatalf("带图请求失败: %v", err)
	}
	msgs := bodies[0]["messages"].([]any)
	content := msgs[0].(map[string]any)["content"].([]any)
	part0 := content[0].(map[string]any)
	part1 := content[1].(map[string]any)
	if part0["type"] != "text" || part0["text"] != "这张图是什么" {
		t.Fatalf("text part 不对: %+v", part0)
	}
	if part1["type"] != "image_url" {
		t.Fatalf("image part 类型不对: %+v", part1)
	}
	url := part1["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Fatalf("data URL 前缀不对: %s", url)
	}
}
