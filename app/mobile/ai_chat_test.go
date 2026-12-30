// 移动端 AI 聊天端点测试（2026-12-29）：会话 CRUD 走真实临时库；SSE 流式
// 与取消走 fake ChatEngine（引擎本体在 guiweb，本包只验证帧写出、事件按
// 会话过滤与终态收口）。遵循 server_test.go 的临时库模式，不碰真实数据。
package mobile

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"todo-mcp/app/store"
)

// fakeChatEngine 实现 ChatEngine：记录调用，Send 成功后按 script 往所有已
// 注册订阅推事件（handler 先订阅再 Send，此时订阅必然已建立）。
type fakeChatEngine struct {
	mu       sync.Mutex
	sent     []string
	canceled []string
	subs     []chan ChatEvent
	script   []ChatEvent
	sendErr  error
}

func (f *fakeChatEngine) Send(sessionID, text string) (*store.AIMessage, error) {
	f.mu.Lock()
	f.sent = append(f.sent, sessionID+"|"+text)
	subs := append([]chan ChatEvent(nil), f.subs...)
	f.mu.Unlock()
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	go func() {
		for _, ev := range f.script {
			for _, ch := range subs {
				ch <- ev
			}
		}
	}()
	return &store.AIMessage{ID: "m1", SessionID: sessionID, Role: store.AIRoleUser, Content: text}, nil
}

func (f *fakeChatEngine) Cancel(sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, sessionID)
}

func (f *fakeChatEngine) Subscribe() (<-chan ChatEvent, func()) {
	ch := make(chan ChatEvent, 32)
	f.mu.Lock()
	f.subs = append(f.subs, ch)
	f.mu.Unlock()
	var once sync.Once
	return ch, func() { once.Do(func() { close(ch) }) }
}

func (f *fakeChatEngine) canceledIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.canceled...)
}

// newChatServer 起服务并注入 fake 引擎。
func newChatServer(t *testing.T, engine *fakeChatEngine) (*Server, string) {
	t.Helper()
	srv, token := newTestServer(t)
	srv.SetChatEngine(engine)
	return srv, token
}

// TestAIChatSessionCRUD 会话生命周期：新建 → 列表 → 消息 → 删除（真实 store）。
func TestAIChatSessionCRUD(t *testing.T) {
	srv, token := newTestServer(t)

	// 新建（标题可空）
	resp, data := httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions"), token,
		map[string]any{"title": "手机上问的"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("新建会话应 200，实际 %d: %s", resp.StatusCode, data)
	}
	var created struct {
		Session *store.AISession `json:"session"`
	}
	if err := json.Unmarshal(data, &created); err != nil || created.Session == nil {
		t.Fatalf("响应应含 session: %v %s", err, data)
	}
	id := created.Session.ID
	if created.Session.Title != "手机上问的" {
		t.Fatalf("标题应落库: %+v", created.Session)
	}

	// 列表含该会话
	resp, data = httpDo(t, http.MethodGet, apiURL(srv, token, "/api/ai/sessions"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表应 200，实际 %d", resp.StatusCode)
	}
	if !strings.Contains(string(data), id) {
		t.Fatalf("列表应含新会话 %s: %s", id, data)
	}

	// 消息（空会话返回空数组，不 404）
	resp, data = httpDo(t, http.MethodGet, apiURL(srv, token, "/api/ai/sessions/"+id+"/messages"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("消息应 200，实际 %d", resp.StatusCode)
	}
	if !strings.Contains(string(data), `"messages"`) {
		t.Fatalf("响应应含 messages: %s", data)
	}

	// 删除后再列表应不含它
	resp, data = httpDo(t, http.MethodDelete, apiURL(srv, token, "/api/ai/sessions/"+id), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("删除应 200，实际 %d: %s", resp.StatusCode, data)
	}
	_, data = httpDo(t, http.MethodGet, apiURL(srv, token, "/api/ai/sessions"), token, nil)
	if strings.Contains(string(data), id) {
		t.Fatalf("删除后列表不应含该会话: %s", data)
	}
}

// TestAIChatDeleteMissingSession404 删除不存在会话应 404（isNotFound 匹配
// store 的「未找到 AI 会话」错误串），与任务删除的 404 语义一致。
func TestAIChatDeleteMissingSession404(t *testing.T) {
	srv, token := newTestServer(t)
	resp, data := httpDo(t, http.MethodDelete, apiURL(srv, token, "/api/ai/sessions/does-not-exist"), token, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("删除不存在会话应 404，实际 %d: %s", resp.StatusCode, data)
	}
}

// TestAIChatSendSSE 验证流式帧格式、事件按会话过滤与终态收口：其他会话的
// 事件不转发，本会话的 ai:done 到达即结束流。
func TestAIChatSendSSE(t *testing.T) {
	engine := &fakeChatEngine{script: []ChatEvent{
		{Name: "ai:delta", Payload: map[string]any{"sessionId": "other", "text": "别的会话"}},
		{Name: "ai:delta", Payload: map[string]any{"sessionId": "s1", "text": "你好"}},
		{Name: "ai:tool", Payload: map[string]any{"sessionId": "s1", "name": "list_tasks", "phase": "start"}},
		{Name: "ai:done", Payload: map[string]any{"sessionId": "s1", "cancelled": false}},
		{Name: "ai:delta", Payload: map[string]any{"sessionId": "s1", "text": "终态之后不该出现"}},
	}}
	srv, token := newChatServer(t, engine)

	body := strings.NewReader(`{"text":"在吗"}`)
	req, err := http.NewRequest(http.MethodPost, apiURL(srv, token, "/api/ai/sessions/s1/send"), body)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send 应 200，实际 %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type 应为 text/event-stream，实际 %q", ct)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读流失败: %v", err)
	}
	out := string(raw)

	// 帧格式：event 名 + data 行 + 空行
	if !strings.Contains(out, "event: ai:delta\ndata: ") || !strings.Contains(out, "\n\n") {
		t.Fatalf("SSE 帧格式不对: %q", out)
	}
	// 本会话事件在
	for _, want := range []string{"你好", "list_tasks", "ai:done"} {
		if !strings.Contains(out, want) {
			t.Fatalf("流应含 %q: %q", want, out)
		}
	}
	// 其他会话事件被过滤、终态之后的事件不转发
	for _, unwanted := range []string{"别的会话", "终态之后不该出现"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("流不应含 %q: %q", unwanted, out)
		}
	}
	// Send 收到的会话与文本
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.sent) != 1 || engine.sent[0] != "s1|在吗" {
		t.Fatalf("Send 参数不对: %v", engine.sent)
	}
}

// TestAIChatSendFailure 引擎拒绝（会话忙/模型未配置）→ 400 且不建流。
func TestAIChatSendFailure(t *testing.T) {
	engine := &fakeChatEngine{sendErr: fmt.Errorf("该会话已有一次 AI 回复正在生成")}
	srv, token := newChatServer(t, engine)

	resp, data := httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions/s1/send"), token,
		map[string]any{"text": "在吗"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("引擎拒绝应 400，实际 %d: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "正在生成") {
		t.Fatalf("应带出引擎错误: %s", data)
	}
}

// TestAIChatCancel 取消端点把会话 id 交给引擎。
func TestAIChatCancel(t *testing.T) {
	engine := &fakeChatEngine{}
	srv, token := newChatServer(t, engine)

	resp, _ := httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions/s9/cancel"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel 应 200，实际 %d", resp.StatusCode)
	}
	if got := engine.canceledIDs(); len(got) != 1 || got[0] != "s9" {
		t.Fatalf("应取消 s9: %v", got)
	}
}

// TestAIChatDeleteCancelsGeneration 删除会话前先取消其生成（避免删后仍在写）。
func TestAIChatDeleteCancelsGeneration(t *testing.T) {
	engine := &fakeChatEngine{}
	srv, token := newChatServer(t, engine)

	_, data := httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions"), token, nil)
	var created struct {
		Session *store.AISession `json:"session"`
	}
	if err := json.Unmarshal(data, &created); err != nil || created.Session == nil {
		t.Fatalf("新建会话失败: %v %s", err, data)
	}
	resp, _ := httpDo(t, http.MethodDelete, apiURL(srv, token, "/api/ai/sessions/"+created.Session.ID), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("删除应 200，实际 %d", resp.StatusCode)
	}
	if got := engine.canceledIDs(); len(got) != 1 || got[0] != created.Session.ID {
		t.Fatalf("删除前应取消该会话生成: %v", got)
	}
}

// TestAIChatEngineNotInjected 未注入引擎（独立测试场景）→ 501，其余端点不受影响。
func TestAIChatEngineNotInjected(t *testing.T) {
	srv, token := newTestServer(t)

	resp, data := httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions/s1/send"), token,
		map[string]any{"text": "在吗"})
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("未注入引擎 send 应 501，实际 %d: %s", resp.StatusCode, data)
	}
	resp, _ = httpDo(t, http.MethodPost, apiURL(srv, token, "/api/ai/sessions/s1/cancel"), token, nil)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("未注入引擎 cancel 应 501，实际 %d", resp.StatusCode)
	}
	// 会话列表不依赖引擎
	resp, _ = httpDo(t, http.MethodGet, apiURL(srv, token, "/api/ai/sessions"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表不依赖引擎应 200，实际 %d", resp.StatusCode)
	}
}

// TestAIChatRequiresToken 聊天端点同样受令牌保护。
func TestAIChatRequiresToken(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, _ := httpDo(t, http.MethodGet, apiURL(srv, "", "/api/ai/sessions"), "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无令牌应 401，实际 %d", resp.StatusCode)
	}
}
