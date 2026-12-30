package guiweb

// 父子任务 AI 继承回归（2026-12-11-task-parent-child，AC9）：GUI 内 AI 引擎
// 进程内直调 mcp.BuildToolDefs 的同一份工具定义（AGENTS.md「MCP 自洽」），
// store/mcp 扩展的 parent_id 无需改动即对 AI 生效——本测试用脚本化模型两轮
// 调用（建父 → 从工具结果取父 id 建子）证明链路真实落地。

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"todo-mcp/app/store"
)

// lastToolResultID 从回放请求体里取最后一条 tool 消息结果的任务 id
// （工具结果是 taskOut JSON，模型据此拿到新建任务的 id）。
func lastToolResultID(t *testing.T, body map[string]any) string {
	t.Helper()
	msgs, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("请求体缺少 messages: %+v", body)
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if !ok || m["role"] != "tool" {
			continue
		}
		content, _ := m["content"].(string)
		var task struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(content), &task); err != nil || task.ID == "" {
			t.Fatalf("tool 结果不是任务 JSON: %q err=%v", content, err)
		}
		return task.ID
	}
	t.Fatal("请求体里没有 tool 消息")
	return ""
}

func TestAIAgentParentTask(t *testing.T) {
	var bodies []map[string]any
	srv := scriptedOpenAI(t, []func(body map[string]any) []string{
		func(body map[string]any) []string { // 第 1 轮：建父任务
			bodies = append(bodies, body)
			return []string{toolCallChunk("call_1", "create_task", `{"title":"上线功能"}`)}
		},
		func(body map[string]any) []string { // 第 2 轮：从工具结果取父 id 建子
			bodies = append(bodies, body)
			parentID := lastToolResultID(t, body)
			return []string{toolCallChunk("call_2", "create_task",
				fmt.Sprintf(`{"title":"写测试","parent_id":%q}`, parentID))}
		},
		func(body map[string]any) []string { // 第 3 轮：拿到结果后回答
			bodies = append(bodies, body)
			return []string{textChunk("父子任务都建好了")}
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
	if _, err := svc.AISend(sess.ID, "把上线功能拆成父子任务，子任务是写测试", nil); err != nil {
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

	// 任务真的落库：父 + 子，且子的 parent_id 指向父（AI 自动继承 parent_id）。
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("应有两个任务: %v %+v", err, tasks)
	}
	var parent, child *store.Task
	for _, task := range tasks {
		if task.Title == "上线功能" {
			parent = task
		}
		if task.Title == "写测试" {
			child = task
		}
	}
	if parent == nil || child == nil {
		t.Fatalf("父子任务标题不对: %+v", tasks)
	}
	if child.ParentID == nil || *child.ParentID != parent.ID {
		t.Fatalf("子任务 parent_id 应为父 %s，得到 %v", parent.ID, child.ParentID)
	}
}
