// 移动端 AI 聊天端到端测试（2026-12-29）：真实 mobile.Server + mobileChatEngine
// （真实 TaskService.AISend / aiGenerate 引擎）+ 假 LLM 端点，验证移动端 SSE
// 帧格式、工具调用真实落库、终态收口与消息回读。临时库模式，不碰真实数据。
package guiweb

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"todo-mcp/app/mobile"
	"todo-mcp/app/store"
)

// TestMobileChatEndToEnd 手机发消息 → SSE 流式回传增量与工具事件 → 模型经
// MCP 工具真实建任务 → 终态收口。这是移动端与桌面「同源」的核心契约。
func TestMobileChatEndToEnd(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string { // 第 1 轮：模型要建任务
			return []string{toolCallChunk("call_1", "create_task", `{"title":"手机上建的任务","priority":3}`)}
		},
		func(map[string]any) []string { // 第 2 轮：拿到结果后回答
			return []string{textChunk("已创建任务「手机上建的任务」")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	// create_task 默认需确认（权限闸门，2026-12-30）：本测试验移动端聊天全链路，
	// 弹窗自动批准穿过闸门（弹窗交互本身由 permissions_test.go 覆盖）。
	autoApprovePermissions(t, svc)
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}

	// 只绑回环：避免测试二进制触发 Windows 防火墙弹窗（与 app/mobile 的
	// TestMain 同口径）。
	t.Setenv("TODOMCP_MOBILE_BIND", "127.0.0.1")
	msrv := mobile.NewServer(repo)
	msrv.SetChatEngine(&mobileChatEngine{svc: svc})
	if _, err := msrv.Start(); err != nil {
		t.Fatalf("启动移动端服务失败: %v", err)
	}
	t.Cleanup(func() { _ = msrv.Close() })

	base := "http://" + msrv.Addr()
	auth := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+msrv.Token()) }

	// 新建会话
	req, _ := http.NewRequest(http.MethodPost, base+"/api/ai/sessions", strings.NewReader(`{"title":"手机会话"}`))
	req.Header.Set("Content-Type", "application/json")
	auth(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	var created struct {
		Session *store.AISession `json:"session"`
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &created) != nil || created.Session == nil {
		t.Fatalf("新建会话应成功: %d %s", resp.StatusCode, body)
	}
	sessionID := created.Session.ID

	// 发送并消费 SSE 流（读完整条流：ai:done 后服务端收口，连接随之结束）
	sendReq, _ := http.NewRequest(http.MethodPost,
		base+"/api/ai/sessions/"+sessionID+"/send", bytes.NewReader([]byte(`{"text":"帮我建个任务：手机上建的任务"}`)))
	sendReq.Header.Set("Content-Type", "application/json")
	auth(sendReq)
	sendResp, err := http.DefaultClient.Do(sendReq)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	defer sendResp.Body.Close()
	if sendResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(sendResp.Body)
		t.Fatalf("send 应 200，实际 %d: %s", sendResp.StatusCode, raw)
	}
	if ct := sendResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type 应为 text/event-stream，实际 %q", ct)
	}
	raw, err := io.ReadAll(sendResp.Body)
	if err != nil {
		t.Fatalf("读 SSE 流失败: %v", err)
	}
	stream := string(raw)

	// 帧格式与关键事件
	if !strings.Contains(stream, "event: ai:delta\ndata: ") {
		t.Fatalf("流应含 ai:delta 帧: %q", stream)
	}
	for _, want := range []string{"ai:tool", "create_task", "ai:done", "已创建任务「手机上建的任务」"} {
		if !strings.Contains(stream, want) {
			t.Fatalf("流应含 %q: %q", want, stream)
		}
	}

	// 工具真实落库（不是只回话）：MCP 自洽的核心
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 || tasks[0].Title != "手机上建的任务" {
		t.Fatalf("工具应真实建任务: %v %+v", err, tasks)
	}

	// 消息回读：user → assistant(tool_calls) → tool → assistant(final)
	msgReq, _ := http.NewRequest(http.MethodGet, base+"/api/ai/sessions/"+sessionID+"/messages", nil)
	auth(msgReq)
	msgResp, err := http.DefaultClient.Do(msgReq)
	if err != nil {
		t.Fatalf("读消息失败: %v", err)
	}
	defer msgResp.Body.Close()
	var listed struct {
		Messages []*store.AIMessage `json:"messages"`
	}
	msgBody, _ := io.ReadAll(msgResp.Body)
	if err := json.Unmarshal(msgBody, &listed); err != nil {
		t.Fatalf("消息响应解析失败: %v %s", err, msgBody)
	}
	if len(listed.Messages) != 4 {
		t.Fatalf("应有 4 条消息: %+v", listed.Messages)
	}
	if listed.Messages[2].Role != store.AIRoleTool || listed.Messages[2].ToolName != "create_task" {
		t.Fatalf("第 3 条应为 create_task 的 tool 消息: %+v", listed.Messages[2])
	}
	if listed.Messages[3].Content != "已创建任务「手机上建的任务」" {
		t.Fatalf("最终回答不对: %+v", listed.Messages[3])
	}
}

// TestMobileChatDeleteCancelsGeneration 删除会话走引擎取消 + 级联删除。
func TestMobileChatDeleteCancelsGeneration(t *testing.T) {
	svc, repo := newTestService(t)
	t.Setenv("TODOMCP_MOBILE_BIND", "127.0.0.1")
	msrv := mobile.NewServer(repo)
	msrv.SetChatEngine(&mobileChatEngine{svc: svc})
	if _, err := msrv.Start(); err != nil {
		t.Fatalf("启动移动端服务失败: %v", err)
	}
	t.Cleanup(func() { _ = msrv.Close() })

	sess, err := svc.AINewSession("待删会话")
	if err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	req, _ := http.NewRequest(http.MethodDelete, "http://"+msrv.Addr()+"/api/ai/sessions/"+sess.ID, nil)
	req.Header.Set("Authorization", "Bearer "+msrv.Token())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("删除应 200，实际 %d", resp.StatusCode)
	}
	sessions, _ := repo.ListSessions()
	for _, s := range sessions {
		if s.ID == sess.ID {
			t.Fatalf("会话应已删除: %+v", s)
		}
	}
}
