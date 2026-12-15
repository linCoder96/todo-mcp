package mcp

// 任务定时（recurrence）MCP 工具测试（2026-12-15）：经进程内直调 ToolDef 验证
// create_task/update_task/list_tasks 的 recurrence 通路与非法表达式拒绝。临时库，
// 不碰真实数据。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// toolTaskRecurrence 只取关心字段的瘦影。
type toolTaskRecurrence struct {
	ID         string  `json:"id"`
	Recurrence *string `json:"recurrence"`
}

func TestRecurrenceTaskTools(t *testing.T) {
	defs := newToolDefRepo(t)
	ctx := context.Background()

	created := mustInvoke[toolTaskRecurrence](t, defs, "create_task",
		`{"title":"工作日站会","recurrence":"0 9 * * 1-5"}`)
	if created.Recurrence == nil || *created.Recurrence != "0 9 * * 1-5" {
		t.Fatalf("create_task 应落 recurrence，得到 %v", created.Recurrence)
	}

	// 非法 cron 被拒（错误信息含中文文案）。
	if _, err := InvokeTool(ctx, defs, "create_task",
		json.RawMessage(`{"title":"坏规则","recurrence":"60 9 * * *"}`)); err == nil {
		t.Fatal("非法 cron 应被 create_task 拒绝")
	} else if !strings.Contains(err.Error(), "超出范围") {
		t.Fatalf("错误应说明范围问题: %v", err)
	}

	// list_tasks 回显 recurrence（用 map 取原始 JSON，避免依赖瘦影）。
	raw := mustInvoke[map[string]any](t, defs, "list_tasks", `{"limit":50}`)
	var listed *string
	if tasksAny, ok := raw["tasks"].([]any); ok && len(tasksAny) == 1 {
		if m, ok := tasksAny[0].(map[string]any); ok {
			if s, ok := m["recurrence"].(string); ok {
				listed = &s
			}
		}
	}
	if listed == nil || *listed != "0 9 * * 1-5" {
		t.Fatalf("list_tasks 应回显 recurrence，得到 %v", listed)
	}

	// update_task：覆盖 + 显式 null 清除。
	updated := mustInvoke[toolTaskRecurrence](t, defs, "update_task",
		`{"id":"`+created.ID+`","recurrence":"0 18 * * *"}`)
	if updated.Recurrence == nil || *updated.Recurrence != "0 18 * * *" {
		t.Fatalf("update_task 应覆盖 recurrence，得到 %v", updated.Recurrence)
	}
	cleared := mustInvoke[toolTaskRecurrence](t, defs, "update_task",
		`{"id":"`+created.ID+`","recurrence":null}`)
	if cleared.Recurrence != nil {
		t.Fatalf("传 null 应清除 recurrence，得到 %v", cleared.Recurrence)
	}

	// 非法 cron 经 update_task 也被拒。
	if _, err := InvokeTool(ctx, defs, "update_task",
		json.RawMessage(`{"id":"`+created.ID+`","recurrence":"0 9 * * 8"}`)); err == nil {
		t.Fatal("非法 cron 应被 update_task 拒绝")
	}
}
