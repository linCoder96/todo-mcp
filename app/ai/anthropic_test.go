// Anthropic 适配器测试：httptest 假端点回放 event:/data: 形态的 SSE。
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnthropicStreamText(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey, gotVersion = r.Header.Get("x-api-key"), r.Header.Get("anthropic-version")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\n"+
			`data: {"type":"message_start","message":{"id":"msg_1"}}`+"\n\n")
		fmt.Fprint(w, "event: ping\ndata: {\"type\":\"ping\"}\n\n")
		fmt.Fprint(w, "event: content_block_start\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"今天"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"有 3 条任务"}}`+"\n\n")
		fmt.Fprint(w, "event: message_delta\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`+"\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()

	p, err := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-sonnet-4-5"})
	if err != nil {
		t.Fatalf("构造 provider 失败: %v", err)
	}
	var text string
	msg, finish, err := p.StreamChat(context.Background(), ChatRequest{
		System:   "系统提示",
		Messages: []Message{{Role: RoleUser, Content: "盘点"}},
	}, func(d StreamDelta) error { text += d.Text; return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if msg.Content != "今天有 3 条任务" || finish != FinishStop || text != "今天有 3 条任务" {
		t.Fatalf("聚合结果不对: msg=%+v finish=%s text=%s", msg, finish, text)
	}
	if gotPath != "/v1/messages" || gotKey != "ak-test" || gotVersion == "" {
		t.Fatalf("路径/鉴权头不对: %s %s %s", gotPath, gotKey, gotVersion)
	}
	// system 是顶层字段而非消息；max_tokens 有默认值
	if gotBody["system"] != "系统提示" || gotBody["max_tokens"].(float64) != anthropicMaxTokensCap {
		t.Fatalf("system/max_tokens 不对: %+v", gotBody)
	}
}

func TestAnthropicStreamToolUse(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_start\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"我先查一下"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_start\n"+
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"list_tasks"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"status\":"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"0}"}}`+"\n\n")
		fmt.Fprint(w, "event: message_delta\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`+"\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv.URL, APIKey: "ak", Model: "m"})
	msg, finish, err := p.StreamChat(context.Background(), ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "查任务"}},
	}, func(StreamDelta) error { return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if msg.Content != "我先查一下" || finish != FinishToolCalls {
		t.Fatalf("文本+工具混合聚合不对: %+v finish=%s", msg, finish)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "toolu_1" ||
		msg.ToolCalls[0].Name != "list_tasks" || msg.ToolCalls[0].Arguments != `{"status":0}` {
		t.Fatalf("分片参数拼接不对: %+v", msg.ToolCalls)
	}

	// 回放历史：assistant(tool_use) + tool 结果必须合进 user 消息的 tool_result
	req := ChatRequest{Messages: []Message{
		{Role: RoleUser, Content: "查任务"},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "toolu_1", Name: "list_tasks", Arguments: `{"status":0}`}}},
		{Role: RoleTool, Content: `{"tasks":[]}`, ToolCallID: "toolu_1"},
	}}
	if _, _, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil }); err != nil {
		t.Fatalf("多轮回放失败: %v", err)
	}
	msgs := gotBody["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("tool 结果应并入 user 消息（共 3 条），实际 %+v", msgs)
	}
	last := msgs[2].(map[string]any)
	if last["role"] != "user" {
		t.Fatalf("tool_result 应在 user 消息里: %+v", last)
	}
	blocks := last["content"].([]any)
	result := blocks[0].(map[string]any)
	if result["type"] != "tool_result" || result["tool_use_id"] != "toolu_1" {
		t.Fatalf("tool_result 块不对: %+v", result)
	}
}

func TestAnthropicErrorPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"invalid x-api-key"}}`)
	}))
	p, _ := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv.URL, APIKey: "bad", Model: "m"})
	if _, _, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil }); err == nil || !strings.Contains(err.Error(), "invalid x-api-key") {
		t.Fatalf("401 应带出 error.message: %v", err)
	}
	srv.Close()

	// 流中 error 事件
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: error\n"+`data: {"type":"error","error":{"message":"overloaded_error"}}`+"\n\n")
	}))
	defer srv2.Close()
	p2, _ := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv2.URL, APIKey: "k", Model: "m"})
	if _, _, err := p2.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil }); err == nil || !strings.Contains(err.Error(), "overloaded") {
		t.Fatalf("流中 error 事件应上抛: %v", err)
	}
}

func TestAnthropicStreamThinking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_start\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"推理片段"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_start\n"+
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n"+
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"结论"}}`+"\n\n")
		fmt.Fprint(w, "event: message_delta\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`+"\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv.URL, APIKey: "k", Model: "m"})
	var deltas []StreamDelta
	msg, finish, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}},
		func(d StreamDelta) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if len(deltas) != 2 || deltas[0].Reasoning != "推理片段" || deltas[1].Text != "结论" {
		t.Fatalf("思考/文本增量不对: %+v", deltas)
	}
	if msg.Content != "结论" || finish != FinishStop {
		t.Fatalf("聚合结果不对: %+v finish=%s", msg, finish)
	}
}

// TestAnthropicUserImages：带图片的 user 消息发成 image 块（base64 source）+
// text 块；无图 user 仍是纯 text 块。
func TestAnthropicUserImages(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`+"\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "anthropic", BaseURL: srv.URL, APIKey: "k", Model: "m"})
	req := ChatRequest{Messages: []Message{{
		Role: RoleUser, Content: "看图",
		Images: []MessageImage{{MIME: "image/png", Data: []byte{0x89, 0x50}}},
	}}}
	if _, _, err := p.StreamChat(context.Background(), req, nil); err != nil {
		t.Fatalf("带图请求失败: %v", err)
	}
	blocks := body["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("应 2 块（image+text），实际 %d: %+v", len(blocks), blocks)
	}
	image := blocks[0].(map[string]any)
	if image["type"] != "image" {
		t.Fatalf("首块应为 image: %+v", image)
	}
	source := image["source"].(map[string]any)
	if source["type"] != "base64" || source["media_type"] != "image/png" {
		t.Fatalf("image source 不对: %+v", source)
	}
	if source["data"] != base64.StdEncoding.EncodeToString([]byte{0x89, 0x50}) {
		t.Fatalf("base64 数据不对: %v", source["data"])
	}
	if blocks[1].(map[string]any)["type"] != "text" {
		t.Fatalf("末块应为 text: %+v", blocks[1])
	}
}
