// AI bindings 与生成引擎测试：临时库 + httptest 假 LLM 端点，不碰真实数据。
// aiEvents 包变量在测试里直接替换以捕获事件流。
package guiweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"todo-mcp/app/ai"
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
	if _, err := svc.AISend(sess.ID, "你好", nil); err == nil || !strings.Contains(err.Error(), "设置页") {
		t.Fatalf("未配置应报错: %v", err)
	}
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}

	userMsg, err := svc.AISend(sess.ID, "你好", nil)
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
	if _, err := svc.AISend(sess.ID, "第一条", nil); err != nil {
		t.Fatalf("第一次发送失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "第二条", nil); err == nil || !strings.Contains(err.Error(), "正在生成") {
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
	if _, err := svc.AISend(sess.ID, "长问题", nil); err != nil {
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

// aiCaptureStatusEvents 捕获全部事件（含 ai:status），用于多会话并发/状态测试。
func aiCaptureStatusEvents(t *testing.T) (status, done, failed chan map[string]any) {
	t.Helper()
	status, done, failed = make(chan map[string]any, 32), make(chan map[string]any, 16), make(chan map[string]any, 16)
	prev := aiEvents
	aiEvents = func(event string, payload map[string]any) {
		switch event {
		case "ai:status":
			status <- payload
		case "ai:done":
			done <- payload
		case "ai:error":
			failed <- payload
		}
	}
	t.Cleanup(func() { aiEvents = prev })
	return
}

// closeOnce 供「测试中途显式放行 + defer 兜底放行」的 gate 使用，避免重复 close panic。
func closeOnce(ch chan struct{}) func() {
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

// waitAIStatus 等到指定会话的指定状态（跳过其他会话/中间状态）。
func waitAIStatus(t *testing.T, ch chan map[string]any, sessionID, want string) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case p := <-ch:
			if p["sessionId"] == sessionID && p["status"] == want {
				return
			}
		case <-timeout:
			t.Fatalf("等待会话 %s 状态 %s 超时", sessionID, want)
		}
	}
}

func TestAIMultiSessionConcurrency(t *testing.T) {
	gateA, gateB := make(chan struct{}), make(chan struct{})
	srvA := fakeOpenAI(t, "A回复", gateA)
	defer srvA.Close()
	srvB := fakeOpenAI(t, "B回复", gateB)
	defer srvB.Close()
	defer close(gateA)
	closeB := closeOnce(gateB)
	defer closeB()
	svc, repo := newTestService(t)
	statuses, done, failed := aiCaptureStatusEvents(t)

	saveCfg := func(baseURL string) {
		t.Helper()
		if _, err := svc.AISaveConfig(store.AIConfig{
			Protocol: store.AIProtocolOpenAI, BaseURL: baseURL, Model: "m",
		}); err != nil {
			t.Fatalf("存配置失败: %v", err)
		}
	}
	saveCfg(srvA.URL)
	sessA, _ := svc.AINewSession("A")
	sessB, _ := svc.AINewSession("B")

	if _, err := svc.AISend(sessA.ID, "a", nil); err != nil {
		t.Fatalf("会话 A 发送失败: %v", err)
	}
	waitAIStatus(t, statuses, sessA.ID, aiStatusWorking)
	// 换配置后再发 B：两条生成各用自己回合开始时的配置，互不阻塞。
	saveCfg(srvB.URL)
	if _, err := svc.AISend(sessB.ID, "b", nil); err != nil {
		t.Fatalf("会话 B 应可与 A 并发发送: %v", err)
	}
	waitAIStatus(t, statuses, sessB.ID, aiStatusWorking)

	// 同一会话内仍拒绝并发（避免事件/落库交错）。
	if _, err := svc.AISend(sessA.ID, "a2", nil); err == nil || !strings.Contains(err.Error(), "正在生成") {
		t.Fatalf("同会话并发应报冲突: %v", err)
	}

	// 只停 A：A 取消并转 idle，B 仍在生成（再发 B 仍冲突即证明）。
	svc.AICancelSession(sessA.ID)
	select {
	case p := <-done:
		if p["sessionId"] != sessA.ID || p["cancelled"] != true {
			t.Fatalf("应只取消会话 A: %+v", p)
		}
	case p := <-failed:
		t.Fatalf("取消不应报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 A 取消超时")
	}
	waitAIStatus(t, statuses, sessA.ID, aiStatusIdle)
	if _, err := svc.AISend(sessB.ID, "b2", nil); err == nil || !strings.Contains(err.Error(), "正在生成") {
		t.Fatalf("B 应仍在生成: %v", err)
	}

	closeB()
	select {
	case p := <-done:
		if p["sessionId"] != sessB.ID || p["cancelled"] == true {
			t.Fatalf("B 应正常完成: %+v", p)
		}
	case p := <-failed:
		t.Fatalf("B 生成报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 B 完成超时")
	}
	waitAIStatus(t, statuses, sessB.ID, aiStatusDone)

	msgsA, _ := repo.ListMessages(sessA.ID)
	msgsB, _ := repo.ListMessages(sessB.ID)
	if len(msgsA) != 1 {
		t.Fatalf("取消的 A 不应落 assistant: %+v", msgsA)
	}
	if len(msgsB) != 2 || msgsB[1].Content != "B回复" {
		t.Fatalf("B 回复未正确落库: %+v", msgsB)
	}
	// A 的槽位已释放（不再起新回合，避免遗留 goroutine 串进后续测试）。
	deadline := time.Now().Add(2 * time.Second)
	for {
		aiRunning.mu.Lock()
		_, busy := aiRunning.bySession[sessA.ID]
		aiRunning.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("A 取消后运行态未释放")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAICancelAllSessions(t *testing.T) {
	gateA, gateB := make(chan struct{}), make(chan struct{})
	srvA := fakeOpenAI(t, "A", gateA)
	defer srvA.Close()
	srvB := fakeOpenAI(t, "B", gateB)
	defer srvB.Close()
	defer close(gateA)
	defer close(gateB)
	svc, _ := newTestService(t)
	statuses, done, failed := aiCaptureStatusEvents(t)
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srvA.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sessA, _ := svc.AINewSession("A")
	sessB, _ := svc.AINewSession("B")
	for _, sid := range []string{sessA.ID, sessB.ID} {
		if _, err := svc.AISend(sid, "问题", nil); err != nil {
			t.Fatalf("发送失败: %v", err)
		}
		waitAIStatus(t, statuses, sid, aiStatusWorking)
	}
	svc.AICancel()
	for i := 0; i < 2; i++ {
		select {
		case p := <-done:
			if p["cancelled"] != true {
				t.Fatalf("取消应带 cancelled: %+v", p)
			}
		case p := <-failed:
			t.Fatalf("取消不应报错: %+v", p)
		case <-time.After(10 * time.Second):
			t.Fatalf("等待全部取消超时")
		}
	}
	// 两个会话的 idle 事件顺序不定，而 waitAIStatus 会丢弃不匹配的事件：
	// 先等 A 会把 B 的 idle 吃掉，再等 B 就超时（Windows CI 上就是这么挂的）。
	// 这里自己收事件，两个会话的 idle 都到齐才算过。
	seenIdle := map[string]bool{}
	for len(seenIdle) < 2 {
		select {
		case p := <-statuses:
			if p["status"] == aiStatusIdle {
				if sid, _ := p["sessionId"].(string); sid != "" {
					seenIdle[sid] = true
				}
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("等待两个会话回到 idle 超时，已收到 %v", seenIdle)
		}
	}
}

func TestAIDeleteSessionKeepsOtherGeneration(t *testing.T) {
	gateA, gateB := make(chan struct{}), make(chan struct{})
	srvA := fakeOpenAI(t, "A", gateA)
	defer srvA.Close()
	srvB := fakeOpenAI(t, "B", gateB)
	defer srvB.Close()
	defer close(gateA)
	closeB := closeOnce(gateB)
	defer closeB()
	svc, _ := newTestService(t)
	statuses, done, failed := aiCaptureStatusEvents(t)
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srvA.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sessA, _ := svc.AINewSession("A")
	sessB, _ := svc.AINewSession("B")
	if _, err := svc.AISend(sessA.ID, "a", nil); err != nil {
		t.Fatalf("A 发送失败: %v", err)
	}
	waitAIStatus(t, statuses, sessA.ID, aiStatusWorking)
	// B 用另一端点：A 的 gate 不放行时 B 仍能独立走完。
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srvB.URL, Model: "m",
	}); err != nil {
		t.Fatalf("切配置失败: %v", err)
	}
	if _, err := svc.AISend(sessB.ID, "b", nil); err != nil {
		t.Fatalf("B 发送失败: %v", err)
	}
	waitAIStatus(t, statuses, sessB.ID, aiStatusWorking)

	if err := svc.AIDeleteSession(sessA.ID); err != nil {
		t.Fatalf("删 A 失败: %v", err)
	}
	select {
	case p := <-done:
		if p["sessionId"] != sessA.ID || p["cancelled"] != true {
			t.Fatalf("应只取消被删会话 A: %+v", p)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 A 取消超时")
	}
	closeB()
	select {
	case p := <-done:
		if p["sessionId"] != sessB.ID {
			t.Fatalf("B 应继续完成: %+v", p)
		}
	case p := <-failed:
		t.Fatalf("B 报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 B 完成超时")
	}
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
	if _, err := svc.AISend(sess.ID, "长问题", nil); err != nil {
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
	if _, err := svc.AISend(sess2.ID, "再来一条", nil); err != nil {
		t.Fatalf("删除后应可立即重新生成: %v", err)
	}
	svc.AICancel()
}

func TestAISendErrorStatus(t *testing.T) {
	svc, _ := newTestService(t)
	statuses, done, failed := aiCaptureStatusEvents(t)
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: "http://127.0.0.1:1", Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "你好", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	waitAIStatus(t, statuses, sess.ID, aiStatusError)
	select {
	case p := <-failed:
		if p["sessionId"] != sess.ID {
			t.Fatalf("错误事件会话不对: %+v", p)
		}
	case p := <-done:
		t.Fatalf("不可达端点不该正常完成: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待错误事件超时")
	}
}

// 序列化形状自检：事件 payload 的 assistant 消息字段名与 bindings wire 一致
// （wire = Go 字段名，无 json tag——与 store.Task 直绑同口径）。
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

// ---------- M3 agent 工具循环 ----------

func TestAIFormatContext(t *testing.T) {
	stats := &store.TaskStats{
		Total: 32, Active: 18, Completed: 14,
		Overdue: 3, DueToday: 5, ByPriority: [4]int{2, 6, 7, 3},
	}
	out := aiFormatContext(stats, nil)
	for _, want := range []string{"32", "18", "今日到期 5", "已逾期 3", "高优先级 3", "已完成 14"} {
		if !strings.Contains(out, want) {
			t.Fatalf("概览缺 %q: %s", want, out)
		}
	}

	fields := []*store.Field{{Name: "紧急度", Type: "number"}}
	out2 := aiFormatContext(stats, fields)
	if !strings.Contains(out2, "紧急度(number)") {
		t.Fatalf("字段清单格式不对: %s", out2)
	}
	if aiFormatContext(nil, nil) != "" {
		t.Fatalf("nil stats 应返回空串")
	}
}

func TestAITrimMessages(t *testing.T) {
	mk := func(role string) ai.Message { return ai.Message{Role: role, Content: "x"} }
	// 预算内原样返回
	small := []ai.Message{mk(ai.RoleUser), mk(ai.RoleAssistant)}
	if got := aiTrimMessages(small); len(got) != 2 {
		t.Fatalf("预算内不应裁剪: %d", len(got))
	}

	// 超预算：保留最近 N 条
	var long []ai.Message
	for i := 0; i < aiContextMaxMessages+10; i++ {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		long = append(long, mk(role))
	}
	got := aiTrimMessages(long)
	if len(got) != aiContextMaxMessages {
		t.Fatalf("裁剪后应为 %d 条: %d", aiContextMaxMessages, len(got))
	}
	if got[0].Content != long[10].Content {
		t.Fatalf("应从最旧开始丢（首条应原第 11 条）")
	}

	// 裁完首条恰是孤儿 tool：继续丢到非 tool 开头
	var orphaned []ai.Message
	for i := 0; i < aiContextMaxMessages; i++ {
		orphaned = append(orphaned, mk(ai.RoleUser))
	}
	orphaned = append(orphaned, mk(ai.RoleAssistant), mk(ai.RoleTool))
	got2 := aiTrimMessages(orphaned)
	if got2[0].Role == ai.RoleTool {
		t.Fatalf("首条不能是孤儿 tool: %+v", got2[0])
	}
	if len(got2) != aiContextMaxMessages {
		t.Fatalf("丢掉孤儿 tool 后长度应仍为预算: %d", len(got2))
	}
}

// scriptedOpenAI 按轮次回放：responders[i] 收到第 i 次请求体（map），返回
// 该轮的 SSE 负载。轮数超出则报测试错误。
func scriptedOpenAI(t *testing.T, responders []func(body map[string]any) []string) *httptest.Server {
	t.Helper()
	round := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if round >= len(responders) {
			t.Errorf("请求轮数超出脚本（第 %d 次）", round+1)
			return
		}
		for _, line := range responders[round](body) {
			fmt.Fprintf(w, "data: %s\n\n", line)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		round++
	}))
}

// toolCallChunk 构造一个 OpenAI 工具调用增量（单分片全量参数）。
func toolCallChunk(id, name, args string) string {
	return fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"%s","function":{"name":"%s","arguments":"%s"}}]}}],"finish_reason":null}`,
		id, name, strings.ReplaceAll(args, `"`, `\"`))
}

func textChunk(text string) string {
	return fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, text)
}

func TestAIAgentToolLoop(t *testing.T) {
	var bodies []map[string]any
	srv := scriptedOpenAI(t, []func(body map[string]any) []string{
		func(body map[string]any) []string { // 第 1 轮：模型要工具
			bodies = append(bodies, body)
			return []string{toolCallChunk("call_1", "create_task", `{"title":"写周报","priority":3}`)}
		},
		func(body map[string]any) []string { // 第 2 轮：拿到结果后回答
			bodies = append(bodies, body)
			return []string{textChunk("已创建任务「写周报」")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	var mu sync.Mutex
	notifyCount := 0
	svc.notify = func() { mu.Lock(); notifyCount++; mu.Unlock() }
	_, done, failed := aiCaptureEvents(t)
	autoApprovePermissions(t, svc) // create_task 默认 confirm，自动批准穿过闸门

	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "帮我建个任务：写周报", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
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

	// 消息序列：user → assistant(tool_calls) → tool → assistant(final)
	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if msgs[1].Role != store.AIRoleAssistant || msgs[1].ToolCallsJSON == "" {
		t.Fatalf("第 2 条应为带调用的 assistant: %+v", msgs[1])
	}
	if !strings.Contains(msgs[1].ToolCallsJSON, "create_task") {
		t.Fatalf("调用数组应含 create_task: %s", msgs[1].ToolCallsJSON)
	}
	if msgs[2].Role != store.AIRoleTool || msgs[2].ToolName != "create_task" || msgs[2].ToolCallID != "call_1" {
		t.Fatalf("tool 消息关联不对: %+v", msgs[2])
	}
	if !strings.Contains(msgs[2].Content, `"title":"写周报"`) {
		t.Fatalf("工具结果应含新任务: %s", msgs[2].Content)
	}
	if msgs[3].Content != "已创建任务「写周报」" {
		t.Fatalf("最终回答不对: %+v", msgs[3])
	}

	// 耗时口径（2026-12-11-chat-timing）：每轮 assistant 带本轮生成耗时、
	// tool 带工具执行耗时；user 恒无耗时。nil 表示「无耗时」（与 0 毫秒区分）。
	if msgs[0].DurationMs != nil {
		t.Fatalf("user 消息不应带耗时: %+v", msgs[0].DurationMs)
	}
	for _, i := range []int{1, 3} {
		if msgs[i].DurationMs == nil {
			t.Fatalf("第 %d 条 assistant 应带本轮耗时: %+v", i+1, msgs[i])
		}
		if *msgs[i].DurationMs < 0 {
			t.Fatalf("耗时不应为负: %d", *msgs[i].DurationMs)
		}
	}
	if msgs[2].DurationMs == nil {
		t.Fatalf("tool 消息应带执行耗时: %+v", msgs[2])
	}

	// 第 2 轮请求应包含完整回放：assistant(tool_calls) + tool 结果
	if len(bodies) != 2 {
		t.Fatalf("应恰好两轮请求: %d", len(bodies))
	}
	msgs2 := bodies[1]["messages"].([]any)
	roles := []string{}
	for _, m := range msgs2 {
		roles = append(roles, m.(map[string]any)["role"].(string))
	}
	want := "system,user,assistant,tool" // system 提示 + 工具指令在最前
	if strings.Join(roles, ",") != want {
		t.Fatalf("第 2 轮回放序列应为 %s，实际 %v", want, roles)
	}

	// 任务真的建进了 store（不是只回话）
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 || tasks[0].Title != "写周报" {
		t.Fatalf("工具应真实建任务: %v %+v", err, tasks)
	}

	// tasks:changed 广播（工具执行后）与 ai:tool 事件
	mu.Lock()
	defer mu.Unlock()
	if notifyCount == 0 {
		t.Fatalf("工具执行后应广播 tasks:changed")
	}
}

func TestAIAgentToolErrorFeedsBack(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string { // 模型传了非法参数
			return []string{toolCallChunk("call_1", "complete_task", `{"id":"不存在的任务"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("那个任务没找到，可能已删除")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	_, done, failed := aiCaptureEvents(t)
	autoApprovePermissions(t, svc) // complete_task 默认 confirm，自动批准穿过闸门
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "完成任务 xyz", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case <-done:
	case p := <-failed:
		t.Fatalf("工具失败不应中断回合: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("超时")
	}
	msgs, _ := repo.ListMessages(sess.ID)
	if len(msgs) != 4 || msgs[2].Role != store.AIRoleTool {
		t.Fatalf("消息序列不对: %+v", msgs)
	}
	if !strings.Contains(msgs[2].Content, "工具执行失败") || !strings.Contains(msgs[2].Content, "未找到任务") {
		t.Fatalf("失败信息应回喂给模型: %s", msgs[2].Content)
	}
}

// stubSearcher 搜索后端桩：记录请求参数、返回固定结果（Bing/Tavily 的真实
// HTTP 行为已在 app/ai 包测试，这里只验引擎装配与派发分支）。
type stubSearcher struct {
	gotQuery string
	gotCount int
}

func (s *stubSearcher) Search(_ context.Context, query string, count int) ([]ai.SearchResult, error) {
	s.gotQuery, s.gotCount = query, count
	return []ai.SearchResult{
		{Title: "Wails v3 文档", URL: "https://wails.io/docs/v3", Snippet: "Go 桌面框架，支持多窗口"},
		{Title: "Wails v3 发布说明", URL: "https://example.com/post", Snippet: "Beta 已发布"},
	}, nil
}

// TestAIAgentWebSearch 端到端：配置搜索源 → 第 1 轮模型调 web_search（工具
// 定义应出现在请求里）→ 结果文本化落库回喂 → 第 2 轮模型总结。搜索只读外部
// 信息，不广播 tasks:changed。
func TestAIAgentWebSearch(t *testing.T) {
	stub := &stubSearcher{}
	prev := aiNewSearcher
	aiNewSearcher = func(*store.AIConfig) ai.SearchProvider { return stub }
	defer func() { aiNewSearcher = prev }()

	var bodies []map[string]any
	srv := scriptedOpenAI(t, []func(body map[string]any) []string{
		func(body map[string]any) []string { // 第 1 轮：模型要联网搜索
			bodies = append(bodies, body)
			return []string{toolCallChunk("call_1", "web_search", `{"query":"wails v3","count":2}`)}
		},
		func(body map[string]any) []string { // 第 2 轮：拿到结果总结
			bodies = append(bodies, body)
			return []string{textChunk("wails v3 的资料如下：…")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	var mu sync.Mutex
	notifyCount := 0
	svc.notify = func() { mu.Lock(); notifyCount++; mu.Unlock() }
	_, done, failed := aiCaptureEvents(t)
	autoApprovePermissions(t, svc) // create_task 默认 confirm，自动批准穿过闸门

	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
		SearchProvider: store.AISearchBing,
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "搜一下 wails v3 是什么", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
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

	// 参数应原样传给搜索后端
	if stub.gotQuery != "wails v3" || stub.gotCount != 2 {
		t.Fatalf("搜索参数不对: query=%q count=%d", stub.gotQuery, stub.gotCount)
	}
	// web_search 应出现在第 1 轮的工具清单里
	toolsJSON, _ := json.Marshal(bodies[0]["tools"])
	if !strings.Contains(string(toolsJSON), `"web_search"`) {
		t.Fatalf("第 1 轮请求应声明 web_search 工具: %s", toolsJSON)
	}
	// system 应带联网搜索使用说明
	sysMsg := bodies[0]["messages"].([]any)[0].(map[string]any)
	if sysMsg["role"] != "system" || !strings.Contains(sysMsg["content"].(string), "联网搜索") {
		t.Fatalf("system 应含联网搜索说明: %+v", sysMsg)
	}

	// 消息序列：user → assistant(tool_calls) → tool(搜索结果) → assistant(final)
	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if msgs[2].Role != store.AIRoleTool || msgs[2].ToolName != "web_search" || msgs[2].ToolCallID != "call_1" {
		t.Fatalf("tool 消息关联不对: %+v", msgs[2])
	}
	for _, want := range []string{"Wails v3 文档", "https://wails.io/docs/v3", "多窗口", "Wails v3 发布说明"} {
		if !strings.Contains(msgs[2].Content, want) {
			t.Fatalf("搜索结果回喂缺 %q: %s", want, msgs[2].Content)
		}
	}
	if msgs[2].DurationMs == nil {
		t.Fatalf("tool 消息应带执行耗时: %+v", msgs[2])
	}

	// 搜索不改任务库 → 不广播 tasks:changed
	mu.Lock()
	defer mu.Unlock()
	if notifyCount != 0 {
		t.Fatalf("web_search 不应广播 tasks:changed: %d", notifyCount)
	}
}

// TestAIWebSearchDisabled 未配置搜索源时：web_search 不进工具清单，模型硬调
// 该名按「未知工具」失败回喂（引擎不崩、回合继续）。
func TestAIWebSearchDisabled(t *testing.T) {
	prev := aiNewSearcher
	aiNewSearcher = func(*store.AIConfig) ai.SearchProvider { return nil }
	defer func() { aiNewSearcher = prev }()

	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string { // 模型无视清单硬调 web_search
			return []string{toolCallChunk("call_1", "web_search", `{"query":"x"}`)}
		},
		func(map[string]any) []string { // 拿到失败回喂后收尾
			return []string{textChunk("搜索不可用")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	var mu sync.Mutex
	notifyCount := 0
	svc.notify = func() { mu.Lock(); notifyCount++; mu.Unlock() }
	_, done, failed := aiCaptureEvents(t)
	autoApprovePermissions(t, svc) // create_task 默认 confirm，自动批准穿过闸门

	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "搜一下", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case <-done:
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}

	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if msgs[2].ToolName != "web_search" || !strings.Contains(msgs[2].Content, "未知工具") {
		t.Fatalf("未启用时硬调 web_search 应按未知工具失败回喂: %+v content=%s", msgs[2], msgs[2].Content)
	}
	if !strings.Contains(msgs[3].Content, "搜索不可用") {
		t.Fatalf("回合应在失败回喂后继续: %+v", msgs[3])
	}
	mu.Lock()
	defer mu.Unlock()
	if notifyCount != 0 {
		t.Fatalf("未知工具失败路径也不应广播 tasks:changed: %d", notifyCount)
	}
}

// TestAIAgentCancelMidLoop 工具循环无上限（2026-12-14 用户拍板去掉轮数限制），
// 靠手动停止兜底：模型无限调工具 → 跑出两轮后手动取消 → ai:done(cancelled)，
// 已发生的轮次全部落库、取消路径不报 error。
func TestAIAgentCancelMidLoop(t *testing.T) {
	round := 0
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		round++
		n := round
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", toolCallChunk(fmt.Sprintf("call_%d", n), "get_stats", `{}`))
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	svc, repo := newTestService(t)
	_, done, failed := aiCaptureEvents(t)
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISend(sess.ID, "统计一下", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}

	// 等循环跑出至少两轮（user + (assistant,tool)×2 = 5 条）
	deadline := time.Now().Add(10 * time.Second)
	for {
		msgs, _ := repo.ListMessages(sess.ID)
		if len(msgs) >= 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等两轮工具调用超时")
		}
		time.Sleep(20 * time.Millisecond)
	}
	svc.AICancel()

	select {
	case payload := <-done:
		if payload["cancelled"] != true {
			t.Fatalf("取消应带 cancelled 标记: %+v", payload)
		}
	case p := <-failed:
		t.Fatalf("取消路径不应报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待取消超时")
	}
}

// TestAISendWithAttachments：带附件发送——图片转多模态内容、文本文件内联
// 正文、二进制只给路径；attachments_json 落库可回放；历史转换两轮一致。
func TestAISendWithAttachments(t *testing.T) {
	var gotBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBodies = append(gotBodies, body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"收到"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	svc, repo := newTestService(t)
	if _, err := svc.AISaveConfig(store.AIConfig{Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m"}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	sess, err := svc.AINewSession("")
	if err != nil {
		t.Fatal(err)
	}

	// 三个附件：一张 png、一个文本 md、一个二进制
	png := testChatPNG(t)
	img, err := svc.AIPutChatAttachment(sess.ID, "截图.png", png)
	if err != nil {
		t.Fatalf("上传图片失败: %v", err)
	}
	txt, err := svc.AIPutChatAttachment(sess.ID, "说明.md", []byte("# 标题\n正文内容"))
	if err != nil {
		t.Fatalf("上传文本失败: %v", err)
	}
	bin, err := svc.AIPutChatAttachment(sess.ID, "数据.bin", []byte{0x00, 0x01, 0x02, 0x00, 0x03})
	if err != nil {
		t.Fatalf("上传二进制失败: %v", err)
	}

	msg, err := svc.AISend(sess.ID, "看看这些", []store.ChatAttachment{*img, *txt, *bin})
	if err != nil {
		t.Fatalf("带附件发送失败: %v", err)
	}
	if msg.AttachmentsJSON == "" || !strings.Contains(msg.AttachmentsJSON, img.StoredName) {
		t.Fatalf("attachments_json 未落库: %q", msg.AttachmentsJSON)
	}

	// 等生成完成（事件流收口）
	_, done, _ := aiCaptureEvents(t)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("生成超时")
	}

	if len(gotBodies) == 0 {
		t.Fatal("假端点未收到请求")
	}
	// user 消息在 system 之后，按 role 定位
	var content []any
	for _, m := range gotBodies[0]["messages"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "user" {
			content = mm["content"].([]any)
			break
		}
	}
	if content == nil {
		t.Fatal("请求里没有 user 消息")
	}
	// parts：text + 1 image_url（文本/二进制并入正文）
	imgParts := 0
	for _, p := range content {
		if p.(map[string]any)["type"] == "image_url" {
			imgParts++
		}
	}
	if imgParts != 1 {
		t.Fatalf("应发 1 个图片 part，实际 %d: %+v", imgParts, content)
	}
	// 文本附件正文与二进制路径都进消息正文
	var allText string
	for _, p := range content {
		if pt, ok := p.(map[string]any)["text"].(string); ok {
			allText += pt
		}
	}
	if !strings.Contains(allText, "正文内容") || !strings.Contains(allText, "【附件：说明.md】") {
		t.Fatalf("文本附件未内联: %q", allText)
	}
	if !strings.Contains(allText, "【附件：数据.bin】") {
		t.Fatalf("二进制附件未给路径: %q", allText)
	}

	// 历史回放（第二轮发送）与当轮一致：正文含附件、图片 part 数不变
	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("读回消息失败: %v", err)
	}
	converted := aiConvertMessages(repo, msgs)
	if len(converted) == 0 {
		t.Fatal("历史转换结果为空")
	}
	first := converted[0]
	if len(first.Images) != 1 || first.Images[0].MIME != "image/png" {
		t.Fatalf("回放应带 1 张图: %+v", first.Images)
	}
	if !strings.Contains(first.Content, "正文内容") || !strings.Contains(first.Content, "数据.bin") {
		t.Fatalf("回放正文缺附件内容: %q", first.Content)
	}

	// 超量附件被拒绝
	if _, err := svc.AISend(sess.ID, "再来", make([]store.ChatAttachment, store.MaxChatAttachmentsPerMsg+1)); err == nil {
		t.Fatal("超量附件应报错")
	}
	// 文本与附件都空被拒绝
	if _, err := svc.AISend(sess.ID, "  ", nil); err == nil {
		t.Fatal("空消息应报错")
	}
}

// testChatPNG 生成最小 PNG 字节（guiweb 测试内自足，不依赖 store 内部测试符号）。
func testChatPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
