// AI bindings 与生成引擎测试：临时库 + httptest 假 LLM 端点，不碰真实数据。
// aiEvents 包变量在测试里直接替换以捕获事件流。
package guiweb

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"todo-mcp/app/store"
)

// fakeOpenAI 起一个 OpenAI 兼容假端点：payload 决定回复文本；gate 非空时
// handler 阻塞直到 gate 关闭（制造「生成中」窗口测冲突/取消）。
func fakeOpenAI(t *testing.T, payload string, gate chan struct{}) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gate != nil {
			<-gate
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"choices":[{"delta":{"content":%q}}]}`+"\n\n", payload)
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

// aiCaptureEvents 替换 aiEvents 捕获事件，返回收集器（测试结束自动还原）。
func aiCaptureEvents(t *testing.T) (deltas *[]string, done, failed chan map[string]any) {
	t.Helper()
	var mu sync.Mutex
	collected := &[]string{}
	done, failed = make(chan map[string]any, 8), make(chan map[string]any, 8)
	prev := aiEvents
	aiEvents = func(event string, payload map[string]any) {
		switch event {
		case "ai:delta":
			mu.Lock()
			*collected = append(*collected, payload["text"].(string))
			mu.Unlock()
		case "ai:done":
			done <- payload
		case "ai:error":
			failed <- payload
		}
	}
	t.Cleanup(func() { aiEvents = prev })
	return collected, done, failed
}

func TestAIConfigBindings(t *testing.T) {
	svc, _ := newTestService(t)

	cfg, err := svc.AIConfig()
	if err != nil || cfg != nil {
		t.Fatalf("未配置应返回 nil,nil: %v %+v", err, cfg)
	}

	saved, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, Model: "test-model", APIKey: "sk-x", Persona: "测试人设",
	})
	if err != nil || saved == nil || saved.Persona != "测试人设" || saved.UpdatedAt <= 0 {
		t.Fatalf("保存/读回失败: %v %+v", err, saved)
	}

	// 非法协议被 store 校验拒绝
	if _, err := svc.AISaveConfig(store.AIConfig{Protocol: "coze"}); err == nil {
		t.Fatalf("非法协议应报错")
	}
}

func TestAITestConfig(t *testing.T) {
	srv := fakeOpenAI(t, "连接成功", nil)
	defer srv.Close()
	svc, _ := newTestService(t)

	reply, err := svc.AITestConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m", APIKey: "k",
	})
	if err != nil || !strings.Contains(reply, "连接成功") {
		t.Fatalf("测试连接失败: %v %q", err, reply)
	}

	// 不可达端点 → 可读错误
	if _, err := svc.AITestConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: "http://127.0.0.1:1", Model: "m",
	}); err == nil {
		t.Fatalf("不可达端点应报错")
	}
}

func TestAISendLifecycle(t *testing.T) {
	srv := fakeOpenAI(t, "你好呀", nil)
	defer srv.Close()
	svc, repo := newTestService(t)
	deltas, done, failed := aiCaptureEvents(t)

	sess, err := svc.AINewSession("")
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}

	// 未配置模型 → 明确报错
	if _, err := svc.AISend(sess.ID, "你好"); err == nil || !strings.Contains(err.Error(), "设置页") {
		t.Fatalf("未配置应报错: %v", err)
	}
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}

	userMsg, err := svc.AISend(sess.ID, "你好")
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if userMsg.Role != store.AIRoleUser || userMsg.Content != "你好" {
		t.Fatalf("user 消息不对: %+v", userMsg)
	}

	select {
	case payload := <-done:
		if payload["cancelled"] == true {
			t.Fatalf("不应被取消: %+v", payload)
		}
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}
	if len(*deltas) != 1 || (*deltas)[0] != "你好呀" {
		t.Fatalf("增量事件不对: %v", *deltas)
	}

	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 2 || msgs[1].Role != store.AIRoleAssistant || msgs[1].Content != "你好呀" {
		t.Fatalf("assistant 消息未正确落库: %v %+v", err, msgs)
	}

	// 会话 updated_at 已刷新，列表把它排前
	sessions, _ := repo.ListSessions()
	if len(sessions) != 1 || sessions[0].ID != sess.ID {
		t.Fatalf("会话列表异常: %+v", sessions)
	}
}

func TestAISendConflict(t *testing.T) {
	gate := make(chan struct{})
	srv := fakeOpenAI(t, "晚点回", gate)
	defer srv.Close()
	svc, _ := newTestService(t)
	_, done, _ := aiCaptureEvents(t)

	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "第一条"); err != nil {
		t.Fatalf("第一次发送失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "第二条"); err == nil || !strings.Contains(err.Error(), "正在生成") {
		t.Fatalf("并发发送应报冲突: %v", err)
	}
	close(gate) // 放行
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}
}

func TestAICancel(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate) // 兜底放行，防止 handler 卡到测试进程退出
	srv := fakeOpenAI(t, "不该出现", gate)
	defer srv.Close()
	svc, repo := newTestService(t)
	_, done, _ := aiCaptureEvents(t)

	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "长问题"); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	svc.AICancel()

	select {
	case payload := <-done:
		if payload["cancelled"] != true {
			t.Fatalf("取消应带 cancelled 标记: %+v", payload)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("等待取消超时")
	}
	msgs, _ := repo.ListMessages(sess.ID)
	if len(msgs) != 1 {
		t.Fatalf("取消后不应落 assistant 消息: %+v", msgs)
	}

	// 空闲后再取消是无害空操作
	svc.AICancel()
}

func TestAIDeleteSessionCancelsGeneration(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	srv := fakeOpenAI(t, "不该出现", gate)
	defer srv.Close()
	svc, repo := newTestService(t)
	_, done, _ := aiCaptureEvents(t)

	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "长问题"); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if err := svc.AIDeleteSession(sess.ID); err != nil {
		t.Fatalf("删会话失败: %v", err)
	}
	select {
	case payload := <-done:
		if payload["cancelled"] != true {
			t.Fatalf("删会话应先取消生成: %+v", payload)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("等待取消超时")
	}
	sessions, _ := repo.ListSessions()
	if len(sessions) != 0 {
		t.Fatalf("会话应已删除: %+v", sessions)
	}
	// 生成通道已释放：能立刻开启下一回合
	sess2, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess2.ID, "再来一条"); err != nil {
		t.Fatalf("删除后应可立即重新生成: %v", err)
	}
	svc.AICancel()
}

// 序列化形状自检：事件 payload 的 assistant 消息字段名与 bindings wire 一致
//（wire = Go 字段名，无 json tag——与 store.Task 直绑同口径）。
func TestAIMessageWireShape(t *testing.T) {
	m := &store.AIMessage{ID: "1", SessionID: "s", Role: "assistant", Content: "hi", CreatedAt: 1}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	for _, key := range []string{`"ID"`, `"SessionID"`, `"Role"`, `"Content"`, `"ToolCallsJSON"`, `"ToolCallID"`, `"ToolName"`, `"CreatedAt"`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("wire 缺字段 %s: %s", key, data)
		}
	}
}
