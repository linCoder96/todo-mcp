// 协作工具（任务动态/统计）的 schema 与出参形状测试（2026-12-08）。
// 业务规则（校验、级联、统计口径）在 store 层已测（comment_test.go / stats_test.go）。
package mcp

import (
	"encoding/json"
	"testing"

	"todo-mcp/app/store"
)

func TestCollabSchemasParse(t *testing.T) {
	// add_comment / list_comments / get_stats 的 schema 必须可解析
	//（resolveSchema 会在解析失败时 panic）
	for _, schema := range []string{addCommentSchema, listCommentsSchema, getStatsSchema} {
		resolved := resolveSchema(schema)
		if resolved == nil {
			t.Fatal("schema 解析返回 nil")
		}
	}
	// list_comments 与任务级工具共用 idSchema：id 必填
	var parsed map[string]any
	if err := json.Unmarshal([]byte(listCommentsSchema), &parsed); err != nil {
		t.Fatal(err)
	}
	if required, ok := parsed["required"].([]any); !ok || len(required) != 1 || required[0] != "id" {
		t.Fatalf("list_comments 应必填 id：%v", parsed["required"])
	}
}

func TestCommentOutShape(t *testing.T) {
	encoded, err := json.Marshal(newCommentOut(&store.TaskComment{
		ID: "c1", TaskID: "t1", Author: "AI", Source: store.CommentSourceMCP,
		Body: "完成实现并通过测试", CreatedAt: 1795500000000,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID        string `json:"id"`
		TaskID    string `json:"task_id"`
		Author    string `json:"author"`
		Source    string `json:"source"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != "c1" || out.TaskID != "t1" || out.Author != "AI" ||
		out.Source != "mcp" || out.Body != "完成实现并通过测试" || out.CreatedAt == "" {
		t.Fatalf("commentOut 形状错误：%s", encoded)
	}
	// 列表映射：空入空出（非 null）
	if empty := newCommentOuts(nil); empty == nil {
		t.Fatal("newCommentOuts 空入应返回空切片（非 nil）")
	}
}

func TestStatsOutShape(t *testing.T) {
	out := statsOut{
		Total: 5, Active: 4, Completed: 1, Overdue: 1, DueToday: 1, Archived: 1,
		ByPriority: map[string]int{"none": 1, "low": 1, "medium": 2, "high": 1},
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"total", "active", "completed", "overdue", "due_today", "archived", "by_priority"} {
		if _, ok := parsed[key]; !ok {
			t.Fatalf("statsOut 缺少 %s：%s", key, encoded)
		}
	}
	byPriority := parsed["by_priority"].(map[string]any)
	for _, key := range []string{"none", "low", "medium", "high"} {
		if _, ok := byPriority[key]; !ok {
			t.Fatalf("by_priority 缺少 %s：%s", key, encoded)
		}
	}
}
