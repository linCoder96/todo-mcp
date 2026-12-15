// Gemini 适配器测试：httptest 假端点回放 alt=sse 流；重点校验 contents
// 转换（model 角色 / functionResponse 对象化）与合成调用 id。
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

func TestGeminiStreamToolCall(t *testing.T) {
	var gotPath, gotKey string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-goog-api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if r.URL.Query().Get("alt") != "sse" {
			t.Errorf("必须 alt=sse")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"我来查"}],"role":"model"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"list_tasks","args":{"status":0}}}],"role":"model"},"finishReason":"STOP"}]}`+"\n\n")
	}))
	defer srv.Close()

	p, err := NewProvider(ProviderConfig{Protocol: "gemini", BaseURL: srv.URL, APIKey: "g-key", Model: "gemini-2.0-flash"})
	if err != nil {
		t.Fatalf("构造 provider 失败: %v", err)
	}
	req := ChatRequest{System: "系统提示", Messages: []Message{{Role: RoleUser, Content: "查任务"}}}
	msg, finish, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if msg.Content != "我来查" || finish != FinishToolCalls {
		t.Fatalf("聚合不对: %+v finish=%s", msg, finish)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "call_1" ||
		msg.ToolCalls[0].Name != "list_tasks" || msg.ToolCalls[0].Arguments != `{"status":0}` {
		t.Fatalf("functionCall 聚合不对: %+v", msg.ToolCalls)
	}
	wantPath := "/v1beta/models/gemini-2.0-flash:streamGenerateContent"
	if gotPath != wantPath || gotKey != "g-key" {
		t.Fatalf("路径/鉴权不对: %s %s", gotPath, gotKey)
	}
	// systemInstruction 顶层字段
	si := gotBody["systemInstruction"].(map[string]any)
	if si["parts"].([]any)[0].(map[string]any)["text"] != "系统提示" {
		t.Fatalf("systemInstruction 不对: %+v", si)
	}

	// 多轮回放：assistant(functionCall) + tool 结果（非 JSON 文本包 {"result":...}）
	req.Messages = append(req.Messages,
		Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_1", Name: "list_tasks", Arguments: `{"status":0}`}}},
		Message{Role: RoleTool, Content: " plainly not json", ToolCallID: "call_1", ToolName: "list_tasks"},
	)
	if _, _, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil }); err != nil {
		t.Fatalf("多轮回放失败: %v", err)
	}
	contents := gotBody["contents"].([]any)
	model := contents[1].(map[string]any)
	if model["role"] != "model" || model["parts"].([]any)[0].(map[string]any)["functionCall"] == nil {
		t.Fatalf("assistant 回放应为 model 角色 + functionCall: %+v", model)
	}
	frUser := contents[2].(map[string]any)
	fr := frUser["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["name"] != "list_tasks" || fr["response"].(map[string]any)["result"] != "plainly not json" {
		t.Fatalf("非 JSON 工具结果应包 result: %+v", fr)
	}

	// JSON 对象结果原样透传（不包 result 层）
	req.Messages[2] = Message{Role: RoleTool, Content: `{"tasks":[],"total":0}`, ToolCallID: "call_1", ToolName: "list_tasks"}
	if _, _, err := p.StreamChat(context.Background(), req, func(StreamDelta) error { return nil }); err != nil {
		t.Fatalf("JSON 结果回放失败: %v", err)
	}
	contents, _ = gotBody["contents"].([]any)
	fr2 := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if _, has := fr2["response"].(map[string]any)["tasks"]; !has {
		t.Fatalf("JSON 对象结果应原样用: %+v", fr2)
	}
}

func TestGeminiErrorPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":403,"message":"API key not valid"}}`)
	}))
	p, _ := NewProvider(ProviderConfig{Protocol: "gemini", BaseURL: srv.URL, APIKey: "bad", Model: "m"})
	if _, _, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil }); err == nil || !strings.Contains(err.Error(), "API key not valid") {
		t.Fatalf("403 应带出 error.message: %v", err)
	}
	srv.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"error":{"code":429,"message":"quota exceeded"}}`+"\n\n")
	}))
	defer srv2.Close()
	p2, _ := NewProvider(ProviderConfig{Protocol: "gemini", BaseURL: srv2.URL, APIKey: "k", Model: "m"})
	if _, _, err := p2.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}}, func(StreamDelta) error { return nil }); err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("流中错误应上抛: %v", err)
	}
}

func TestGeminiStreamThought(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"想一下","thought":true}],"role":"model"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"正式回答"}],"role":"model"},"finishReason":"STOP"}]}`+"\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "gemini", BaseURL: srv.URL, APIKey: "k", Model: "m"})
	var deltas []StreamDelta
	msg, _, err := p.StreamChat(context.Background(), ChatRequest{Messages: []Message{{Role: RoleUser, Content: "x"}}},
		func(d StreamDelta) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("流式对话失败: %v", err)
	}
	if len(deltas) != 2 || deltas[0].Reasoning != "想一下" || deltas[1].Text != "正式回答" {
		t.Fatalf("思考/文本增量不对: %+v", deltas)
	}
	if msg.Content != "正式回答" {
		t.Fatalf("思考流不应进聚合内容: %+v", msg)
	}
}

// TestGeminiUserImages：带图片的 user 消息发成 inlineData part + text part。
func TestGeminiUserImages(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"finishReason":"STOP"}]}`+"\n\n")
	}))
	defer srv.Close()

	p, _ := NewProvider(ProviderConfig{Protocol: "gemini", BaseURL: srv.URL, APIKey: "k", Model: "m"})
	req := ChatRequest{Messages: []Message{{
		Role: RoleUser, Content: "看图",
		Images: []MessageImage{{MIME: "image/png", Data: []byte{0x89, 0x50}}},
	}}}
	if _, _, err := p.StreamChat(context.Background(), req, nil); err != nil {
		t.Fatalf("带图请求失败: %v", err)
	}
	parts := body["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	if len(parts) != 2 {
		t.Fatalf("应 2 个 part，实际 %d: %+v", len(parts), parts)
	}
	inline := parts[0].(map[string]any)["inlineData"].(map[string]any)
	if inline["mimeType"] != "image/png" || inline["data"] != base64.StdEncoding.EncodeToString([]byte{0x89, 0x50}) {
		t.Fatalf("inlineData 不对: %+v", inline)
	}
	if parts[1].(map[string]any)["text"] != "看图" {
		t.Fatalf("text part 不对: %+v", parts[1])
	}
}
