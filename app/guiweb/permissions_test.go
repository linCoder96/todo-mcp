// 工具权限闸门测试（2026-12-30 P1）：目录完整性、策略解析、三态准入全流程
// （deny 阻断 / confirm 批准 / 本会话记住 / 改参重批 / 超时自动拒绝）、
// 审计落库口径。全部走 scriptedOpenAI 假模型 + 临时库，不碰真实数据。
package guiweb

import (
	"strings"
	"testing"
	"time"

	"todo-mcp/app/mcp"
	"todo-mcp/app/store"
)

// permCaptureEvents 捕获权限弹窗与终态事件（ai:permission / ai:done /
// ai:error），供闸门流程测试应答与断言。
func permCaptureEvents(t *testing.T) (perm, done, failed chan map[string]any) {
	t.Helper()
	perm = make(chan map[string]any, 8)
	done = make(chan map[string]any, 8)
	failed = make(chan map[string]any, 8)
	prev := aiEvents
	aiEvents = func(event string, payload map[string]any) {
		switch event {
		case "ai:permission":
			perm <- payload
		case "ai:done":
			done <- payload
		case "ai:error":
			failed <- payload
		}
	}
	t.Cleanup(func() { aiEvents = prev })
	return perm, done, failed
}

// autoApprovePermissions 后台自动应答权限弹窗（存量工具循环测试复用）：
// 捕获 ai:permission 并按 remember 应答，让循环穿过闸门继续跑。须在
// aiCaptureEvents 之后注册（t.Cleanup LIFO 保证事件出口按序还原）。
func autoApprovePermissions(t *testing.T, svc *TaskService) {
	t.Helper()
	prev := aiEvents
	aiEvents = func(event string, payload map[string]any) {
		if event == "ai:permission" {
			if reqID, _ := payload["requestId"].(string); reqID != "" {
				go func() { _ = svc.AiPermissionRespond(reqID, "remember") }()
			}
		}
		if prev != nil {
			prev(event, payload)
		}
	}
	t.Cleanup(func() { aiEvents = prev })
}

// waitDone 等一次生成终态（done 正常 / failed 报错），超时即失败。
func waitDone(t *testing.T, done, failed chan map[string]any) {
	t.Helper()
	select {
	case p := <-done:
		if p["cancelled"] == true {
			t.Fatalf("不应被取消: %+v", p)
		}
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}
}

// auditDecisions 读回全部审计的决策序列（最近在前）。
func auditDecisions(t *testing.T, repo *store.TaskRepo) []*store.ToolAudit {
	t.Helper()
	list, err := repo.ListToolAudit(100)
	if err != nil {
		t.Fatalf("读审计失败: %v", err)
	}
	return list
}

func TestAIToolCatalogIntegrity(t *testing.T) {
	_, repo := newTestService(t)
	entries := aiToolCatalog(repo)
	if len(entries) != 32 {
		t.Fatalf("目录应 32 个工具（30 MCP + web_search + run_command）: %d", len(entries))
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if seen[e.Name] {
			t.Fatalf("工具重复: %s", e.Name)
		}
		seen[e.Name] = true
		if e.Category == "" || e.Description == "" {
			t.Fatalf("%s 缺分类或描述: %+v", e.Name, e)
		}
		if e.Default != store.PolicyAllow && e.Default != store.PolicyConfirm && e.Default != store.PolicyDeny {
			t.Fatalf("%s 默认策略非法: %q", e.Name, e.Default)
		}
	}
	// BuildToolDefs 的每个工具都必须有默认策略——缺失会走 fail-closed 静默 deny
	for _, def := range mcp.BuildToolDefs(repo) {
		if _, ok := aiToolDefaultPolicy[def.Name]; !ok {
			t.Fatalf("MCP 工具 %s 缺默认策略", def.Name)
		}
	}
	if aiToolDefaultPolicy["run_command"] != store.PolicyAllow ||
		aiToolDefaultPolicy["web_search"] != store.PolicyAllow {
		t.Fatal("GUI 专属两工具默认策略口径不对（全量默认允许）")
	}
}

func TestAIResolveToolPolicy(t *testing.T) {
	_, repo := newTestService(t)
	if got := aiResolveToolPolicy(repo, "list_tasks"); got != store.PolicyAllow {
		t.Fatalf("list_tasks 默认应 allow: %s", got)
	}
	if got := aiResolveToolPolicy(repo, "create_task"); got != store.PolicyAllow {
		t.Fatalf("create_task 默认应 allow: %s", got)
	}
	if got := aiResolveToolPolicy(repo, "remove_task"); got != store.PolicyAllow {
		t.Fatalf("remove_task 默认应 allow: %s", got)
	}
	// 目录外未知工具 fail-closed
	if got := aiResolveToolPolicy(repo, "no_such_tool"); got != store.PolicyDeny {
		t.Fatalf("未知工具应 deny: %s", got)
	}
	// 覆盖行优先于默认
	if err := repo.SaveToolPermission("run_command", store.PolicyAllow); err != nil {
		t.Fatalf("保存覆盖失败: %v", err)
	}
	if got := aiResolveToolPolicy(repo, "run_command"); got != store.PolicyAllow {
		t.Fatalf("覆盖应优先: %s", got)
	}
}

func TestToolPermissionCatalogService(t *testing.T) {
	svc, _ := newTestService(t)
	catalog, err := svc.ToolPermissionCatalog()
	if err != nil || len(catalog) != 32 {
		t.Fatalf("目录应 32 项: %v %d", err, len(catalog))
	}
	for _, e := range catalog {
		if e.Overridden || e.Policy != e.Default {
			t.Fatalf("空覆盖库应全为默认: %+v", e)
		}
	}
	if err := svc.SaveToolPermission("no_such_tool", store.PolicyAllow); err == nil {
		t.Fatal("未知工具应报错")
	}
	if err := svc.SaveToolPermission("run_command", "maybe"); err == nil {
		t.Fatal("非法策略应报错")
	}
	if err := svc.SaveToolPermission("run_command", store.PolicyConfirm); err != nil {
		t.Fatalf("保存覆盖失败: %v", err)
	}
	catalog, _ = svc.ToolPermissionCatalog()
	var cmd *ToolPermissionDTO
	for _, e := range catalog {
		if e.Name == "run_command" {
			cmd = e
		}
	}
	if cmd == nil || !cmd.Overridden || cmd.Policy != store.PolicyConfirm || cmd.Default != store.PolicyAllow {
		t.Fatalf("覆盖后目录不对: %+v", cmd)
	}
	if err := svc.ResetToolPermission("run_command"); err != nil {
		t.Fatalf("重置失败: %v", err)
	}
	catalog, _ = svc.ToolPermissionCatalog()
	for _, e := range catalog {
		if e.Name == "run_command" && (e.Overridden || e.Policy != store.PolicyAllow) {
			t.Fatalf("重置后应回默认: %+v", e)
		}
	}
}

func TestAiPermissionRespondValidation(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.AiPermissionRespond("nope", "approve"); err == nil {
		t.Fatal("未知请求应报错")
	}
	if err := svc.AiPermissionRespond("x", "maybe"); err == nil {
		t.Fatal("非法应答应报错")
	}
}

// TestAIAgentDenyToolBlocked：默认 deny 的 remove_task 直接被闸门拦下，
// 模型收到禁止文本、任务零副作用、审计记 blocked 且 ok=NULL。
func TestAIAgentDenyToolBlocked(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string {
			return []string{toolCallChunk("call_1", "remove_task", `{"id":"x"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("已按策略禁止删除")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	// 默认全量允许（2026-12-31）：本用例验证 deny 拦截路径，显式设覆盖
	if err := svc.SaveToolPermission("remove_task", store.PolicyDeny); err != nil {
		t.Fatalf("设 remove_task 为 deny 失败: %v", err)
	}
	_, done, failed := permCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "把那个任务删了", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	waitDone(t, done, failed)

	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if !strings.Contains(msgs[2].Content, "权限策略禁止") {
		t.Fatalf("tool 结果应含禁止文案: %s", msgs[2].Content)
	}

	list := auditDecisions(t, repo)
	if len(list) != 1 {
		t.Fatalf("应恰好 1 条审计: %+v", list)
	}
	a := list[0]
	if a.Tool != "remove_task" || a.Decision != store.DecisionBlocked ||
		a.Policy != store.PolicyDeny || a.OK != nil || a.Source != store.AuditSourceGui ||
		a.SessionID != sess.ID || a.ArgsHash == "" {
		t.Fatalf("审计口径不对: %+v", a)
	}
}

// TestAIAgentConfirmApprove：confirm 工具弹窗批准后执行，审计记 approved。
func TestAIAgentConfirmApprove(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string {
			return []string{toolCallChunk("call_1", "create_task", `{"title":"写周报"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("已批准并创建")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	// 默认全量允许（2026-12-31）：本用例验证 confirm 批准路径，显式设覆盖
	if err := svc.SaveToolPermission("create_task", store.PolicyConfirm); err != nil {
		t.Fatalf("设 create_task 为 confirm 失败: %v", err)
	}
	perm, done, failed := permCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "建个任务：写周报", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case p := <-perm:
		if p["tool"] != "create_task" || p["rememberable"] != true {
			t.Fatalf("弹窗负载不对: %+v", p)
		}
		if err := svc.AiPermissionRespond(p["requestId"].(string), "approve"); err != nil {
			t.Fatalf("应答失败: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("等待权限弹窗超时")
	}
	waitDone(t, done, failed)

	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 || tasks[0].Title != "写周报" {
		t.Fatalf("批准后应真实建任务: %v %+v", err, tasks)
	}
	list := auditDecisions(t, repo)
	if len(list) != 1 || list[0].Decision != store.DecisionApproved ||
		list[0].OK == nil || !*list[0].OK {
		t.Fatalf("审计应记 approved 且执行成功: %+v", list)
	}
}

// TestAIAgentConfirmRememberAndReject：本会话记住让同参调用免弹窗自动放行；
// 改参必须重批，拒绝后零副作用（圆桌会议验收口径）。
func TestAIAgentConfirmRememberAndReject(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string { // 第 1 轮：建「任务一」，弹 remember
			return []string{toolCallChunk("call_1", "create_task", `{"title":"任务一"}`)}
		},
		func(map[string]any) []string { // 第 2 轮：同参重发 → 记住命中，无弹窗
			return []string{toolCallChunk("call_2", "create_task", `{"title":"任务一"}`)}
		},
		func(map[string]any) []string { // 第 3 轮：改参 → 重批，这次拒绝
			return []string{toolCallChunk("call_3", "create_task", `{"title":"任务二"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("结束")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	// 默认已改全量允许（2026-12-31）：本用例验证 confirm 路径，显式设覆盖
	if err := svc.SaveToolPermission("create_task", store.PolicyConfirm); err != nil {
		t.Fatalf("设 create_task 为 confirm 失败: %v", err)
	}
	perm, done, failed := permCaptureEvents(t)
	// 应答者：第 1 个弹窗选 remember，第 2 个（改参）选 reject
	go func() {
		for i := range 2 {
			select {
			case p := <-perm:
				answer := "remember"
				if i == 1 {
					answer = "reject"
				}
				if err := svc.AiPermissionRespond(p["requestId"].(string), answer); err != nil {
					t.Errorf("应答失败: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("等待权限弹窗超时")
				return
			}
		}
	}()
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "批量建任务", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	waitDone(t, done, failed)

	// 拒绝后应无残留弹窗
	select {
	case p := <-perm:
		t.Fatalf("不应再有弹窗: %+v", p)
	default:
	}

	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("查任务失败: %v", err)
	}
	count := 0
	for _, tk := range tasks {
		if tk.Title == "任务一" {
			count++
		} else if tk.Title == "任务二" {
			t.Fatal("改参被拒绝后不应建出任务二")
		}
	}
	if count != 2 {
		t.Fatalf("同参记住应自动放行两次建「任务一」，实际 %d 条: %+v", count, tasks)
	}

	list := auditDecisions(t, repo)
	if len(list) != 3 {
		t.Fatalf("应 3 条审计: %+v", list)
	}
	// 最近在前：denied / remember_approved / remember_approved
	if list[0].Decision != store.DecisionDenied || list[0].OK != nil {
		t.Fatalf("第 3 次应记 denied 未执行: %+v", list[0])
	}
	for _, a := range list[1:] {
		if a.Decision != store.DecisionRememberApproved || a.OK == nil || !*a.OK {
			t.Fatalf("前两次应记 remember_approved 且执行成功: %+v", a)
		}
	}
}

// TestAIAgentConfirmTimeout：弹窗无人应答超时自动拒绝（移动端发起、桌面
// 没人守着的安全语义），零副作用。
func TestAIAgentConfirmTimeout(t *testing.T) {
	old := aiConfirmTimeout
	aiConfirmTimeout = 80 * time.Millisecond
	t.Cleanup(func() { aiConfirmTimeout = old })

	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string {
			return []string{toolCallChunk("call_1", "create_task", `{"title":"不该存在"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("超时未批")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	// 默认全量允许（2026-12-31）：本用例验证 confirm 超时路径，显式设覆盖
	if err := svc.SaveToolPermission("create_task", store.PolicyConfirm); err != nil {
		t.Fatalf("设 create_task 为 confirm 失败: %v", err)
	}
	perm, done, failed := permCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "建任务", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case <-perm:
	case <-time.After(10 * time.Second):
		t.Fatalf("应先收到权限弹窗")
	}
	waitDone(t, done, failed)

	tasks, _ := repo.List(store.TaskFilter{}, 10, 0)
	if len(tasks) != 0 {
		t.Fatalf("超时未批准不应执行: %+v", tasks)
	}
	list := auditDecisions(t, repo)
	if len(list) != 1 || list[0].Decision != store.DecisionAutoDenied || list[0].OK != nil {
		t.Fatalf("审计应记 auto_denied 未执行: %+v", list)
	}
	if msgs, _ := repo.ListMessages(sess.ID); len(msgs) < 3 ||
		!strings.Contains(msgs[2].Content, "超时") {
		t.Fatalf("tool 结果应含超时文案: %+v", msgs)
	}
}

// TestAIAuditSourceMobile：移动端入口的调用审计 source=mobile。
func TestAIAuditSourceMobile(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string {
			return []string{toolCallChunk("call_1", "list_tasks", `{}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("列好了")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	_, done, failed := permCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := (&mobileChatEngine{svc: svc}).Send(sess.ID, "列一下任务"); err != nil {
		t.Fatalf("移动端发送失败: %v", err)
	}
	waitDone(t, done, failed)

	list := auditDecisions(t, repo)
	if len(list) != 1 || list[0].Source != store.AuditSourceMobile ||
		list[0].Decision != store.DecisionAllowed {
		t.Fatalf("移动端 allow 直通的审计口径不对: %+v", list)
	}
}
