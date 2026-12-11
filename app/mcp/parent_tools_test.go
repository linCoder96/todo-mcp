package mcp

// 父子任务 MCP 工具测试（2026-12-11-task-parent-child）：经进程内直调同一份
// ToolDef（GUI 内 AI 引擎与 stdio 共用），验证 create/list/update 的 parent_id
// 通路、完成守卫与删除级联的工具层表现。临时库，不碰真实数据。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// toolTask 是测试用的 taskOut 瘦影（只取关心的字段）。
type toolTask struct {
	ID              string  `json:"id"`
	Title           string  `json:"title"`
	ParentID        *string `json:"parent_id"`
	Status          int     `json:"status"`
	RemovedSubtasks *int    `json:"removed_subtasks"`
}

type toolList struct {
	Total int        `json:"total"`
	Tasks []toolTask `json:"tasks"`
}

func mustInvoke[Out any](t *testing.T, defs []*ToolDef, name, args string) Out {
	t.Helper()
	out, err := InvokeTool(context.Background(), defs, name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s(%s) 失败: %v", name, args, err)
	}
	var result Out
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("%s 出参不是合法 JSON: %v", name, err)
	}
	return result
}

func TestParentTaskTools(t *testing.T) {
	defs := newToolDefRepo(t)
	ctx := context.Background()

	parent := mustInvoke[toolTask](t, defs, "create_task", `{"title":"父任务"}`)
	child := mustInvoke[toolTask](t, defs, "create_task",
		`{"title":"子任务","parent_id":"`+parent.ID+`"}`)
	if child.ParentID == nil || *child.ParentID != parent.ID {
		t.Fatalf("create_task 应落 parent_id=%s，得到 %v", parent.ID, child.ParentID)
	}

	// 业务错误从 InvokeTool 以 error 返回（stdio 下是 isError=true 工具结果）。
	if _, err := InvokeTool(ctx, defs, "create_task",
		json.RawMessage(`{"title":"孤儿","parent_id":"0nope"}`)); err == nil {
		t.Fatal("挂不存在的父应报错")
	} else if !strings.Contains(err.Error(), "父任务不存在") {
		t.Fatalf("错误应说明父任务不存在: %v", err)
	}

	// list_tasks：parent_id=id 取子任务；"null" 取顶层。
	list := mustInvoke[toolList](t, defs, "list_tasks", `{"parent_id":"`+parent.ID+`","limit":50}`)
	if list.Total != 1 || len(list.Tasks) != 1 || list.Tasks[0].ID != child.ID {
		t.Fatalf("按父筛选应只含子任务，得到 total=%d %+v", list.Total, list.Tasks)
	}
	list = mustInvoke[toolList](t, defs, "list_tasks", `{"parent_id":"null","limit":50}`)
	if list.Total != 1 || list.Tasks[0].ID != parent.ID {
		t.Fatalf("parent_id=null 应只取顶层任务，得到 total=%d %+v", list.Total, list.Tasks)
	}

	// update_task：换父与回顶层（store 校验，工具层透传）。
	if _, err := InvokeTool(ctx, defs, "update_task",
		json.RawMessage(`{"id":"`+child.ID+`","parent_id":null}`)); err != nil {
		t.Fatalf("回顶层失败: %v", err)
	}
	list = mustInvoke[toolList](t, defs, "list_tasks", `{"parent_id":"null","limit":50}`)
	found := false
	for _, task := range list.Tasks {
		if task.ID == child.ID {
			found = task.ParentID == nil
		}
	}
	if !found {
		t.Fatal("回顶层后子任务应出现在顶层列表且 parent_id 为 null")
	}
	if _, err := InvokeTool(ctx, defs, "update_task",
		json.RawMessage(`{"id":"`+child.ID+`","parent_id":"`+parent.ID+`"}`)); err != nil {
		t.Fatalf("重新挂父失败: %v", err)
	}

	// 完成守卫：父存在未完成子时 complete_task 拒绝并列出。
	other := mustInvoke[toolTask](t, defs, "create_task",
		`{"title":"另一个子","parent_id":"`+parent.ID+`"}`)
	if _, err := InvokeTool(ctx, defs, "complete_task", json.RawMessage(`{"id":"`+parent.ID+`"}`)); err == nil {
		t.Fatal("父存在未完成子任务时 complete_task 应报错")
	} else if !strings.Contains(err.Error(), "未完成的子任务") {
		t.Fatalf("错误应说明未完成子任务: %v", err)
	}
	mustInvoke[toolTask](t, defs, "complete_task", `{"id":"`+child.ID+`"}`)
	mustInvoke[toolTask](t, defs, "complete_task", `{"id":"`+other.ID+`"}`)
	if _, err := InvokeTool(ctx, defs, "complete_task", json.RawMessage(`{"id":"`+parent.ID+`"}`)); err != nil {
		t.Fatalf("子任务全部完成后父任务应可完成: %v", err)
	}

	// 删除级联：remove_task 出参带 removed_subtasks；子任务确实消失。
	p2 := mustInvoke[toolTask](t, defs, "create_task", `{"title":"待删父"}`)
	mustInvoke[toolTask](t, defs, "create_task", `{"title":"待删子","parent_id":"`+p2.ID+`"}`)
	removed := mustInvoke[toolTask](t, defs, "remove_task", `{"id":"`+p2.ID+`"}`)
	if removed.RemovedSubtasks == nil || *removed.RemovedSubtasks != 1 {
		t.Fatalf("remove_task 应报告级联删除 1 个子任务，得到 %v", removed.RemovedSubtasks)
	}
	list = mustInvoke[toolList](t, defs, "list_tasks", `{"parent_id":"`+p2.ID+`","limit":50}`)
	if list.Total != 0 {
		t.Fatalf("级联删除后子任务应消失，得到 total=%d", list.Total)
	}
}
