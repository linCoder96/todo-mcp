// 批量工具（batch_create / batch_update / batch_complete）的 schema 与出参形状
// 测试（2026-12-09 方向B3）。批量语义在 MCP 层循环调用既有 repo 方法（不新增
// store 行为），端到端行为由临时库 MCP 实机冒烟覆盖；这里只校验 schema 可解析、
// 必填约束与 batchOut 的形状。
package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBatchSchemasParse(t *testing.T) {
	// 三个批量 schema 必须可解析（resolveSchema 解析失败会 panic）
	for _, schema := range []string{batchCreateSchema, batchUpdateSchema, batchIDsSchema} {
		if resolved := resolveSchema(schema); resolved == nil {
			t.Fatal("schema 解析返回 nil")
		}
	}
}

// 批量创建/更新必须暴露 run_at，否则单次定时会被 schema 静默丢弃。
func TestBatchSchemasHaveRunAt(t *testing.T) {
	if !strings.Contains(batchCreateSchema, `"run_at"`) || !strings.Contains(batchUpdateSchema, `"run_at"`) {
		t.Fatal("batch_create/batch_update schema 缺少 run_at")
	}
}

// 端到端：batch_create 落库 run_at；batch_update 传 null 清除。
func TestBatchCreateAndUpdateRunAt(t *testing.T) {
	defs := newToolDefRepo(t)
	ctx := context.Background()
	runAt := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	payload := `{"tasks":[{"title":"单次批量","run_at":"` + runAt + `"}]}`
	out, err := InvokeTool(ctx, defs, "batch_create", json.RawMessage(payload))
	if err != nil {
		t.Fatalf("batch_create 失败: %v", err)
	}
	var created batchOut
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatal(err)
	}
	if created.Succeeded != 1 || created.Results[0].Task == nil || created.Results[0].Task.RunAt == nil {
		t.Fatalf("batch_create 未保留 run_at: %s", out)
	}
	id := created.Results[0].ID
	out, err = InvokeTool(ctx, defs, "batch_update", json.RawMessage(`{"ids":["`+id+`"],"run_at":null}`))
	if err != nil {
		t.Fatalf("batch_update 失败: %v", err)
	}
	var updated batchOut
	if err := json.Unmarshal(out, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Succeeded != 1 || updated.Results[0].Task == nil || updated.Results[0].Task.RunAt != nil {
		t.Fatalf("batch_update 未清除 run_at: %s", out)
	}
}

func TestBatchSchemaRequired(t *testing.T) {
	// batch_create 必填 tasks；batch_update / batch_complete（batchIDsSchema）必填 ids
	assertRequired(t, batchCreateSchema, "tasks")
	assertRequired(t, batchUpdateSchema, "ids")
	assertRequired(t, batchIDsSchema, "ids")
}

func assertRequired(t *testing.T, schema, field string) {
	t.Helper()
	var parsed map[string]any
	if err := json.Unmarshal([]byte(schema), &parsed); err != nil {
		t.Fatal(err)
	}
	required, ok := parsed["required"].([]any)
	if !ok || len(required) != 1 || required[0] != field {
		t.Fatalf("schema 应必填 %s：%v", field, parsed["required"])
	}
}

func TestBatchOutShape(t *testing.T) {
	out := batchOut{
		Total: 3, Succeeded: 2, Failed: 1,
		Results: []batchItemOut{
			{OK: true, ID: "a", Task: &taskOut{ID: "a", Title: "第一条"}},
			{OK: true, ID: "b", Task: &taskOut{ID: "b", Title: "第二条"}},
			{OK: false, Error: "未找到任务 c"},
		},
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Total     int `json:"total"`
		Succeeded int `json:"succeeded"`
		Failed    int `json:"failed"`
		Results   []struct {
			OK    bool   `json:"ok"`
			ID    string `json:"id,omitempty"`
			Error string `json:"error,omitempty"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Total != 3 || decoded.Succeeded != 2 || decoded.Failed != 1 {
		t.Fatalf("batchOut 计数错误：%s", data)
	}
	if len(decoded.Results) != 3 {
		t.Fatalf("results 应有 3 条：%s", data)
	}
	if !decoded.Results[0].OK || decoded.Results[0].ID != "a" {
		t.Fatalf("第 1 条应成功：%.60s", data)
	}
	if decoded.Results[2].OK || decoded.Results[2].Error == "" {
		t.Fatalf("第 3 条应失败且带 error：%.60s", data)
	}
}
