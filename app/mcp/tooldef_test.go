// ToolDef 注册表（进程内直调入口）测试：GUI 内 AI 引擎与 stdio 消费同一份
// 定义，这里验证擦除调用入口的错误分类与 30 个工具的完整性。临时库，不碰真实数据。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"todo-mcp/app/store"
)

func newToolDefRepo(t *testing.T) []*ToolDef {
	t.Helper()
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return BuildToolDefs(store.NewTaskRepo(db))
}

func TestBuildToolDefsCompleteness(t *testing.T) {
	defs := newToolDefRepo(t)
	if len(defs) != 30 {
		t.Fatalf("应有 30 个工具定义，实际 %d", len(defs))
	}
	seen := map[string]bool{}
	for _, def := range defs {
		if def.Name == "" || def.Description == "" || def.InputSchema == "" {
			t.Fatalf("工具定义字段不完整: %+v", def)
		}
		if seen[def.Name] {
			t.Fatalf("工具重名: %s", def.Name)
		}
		seen[def.Name] = true
		var schema map[string]any
		if err := json.Unmarshal([]byte(def.InputSchema), &schema); err != nil {
			t.Fatalf("%s 的 schema 不是合法 JSON: %v", def.Name, err)
		}
	}
	for _, want := range []string{"create_task", "list_tasks", "update_task", "complete_task",
		"get_stats", "batch_create", "add_comment", "attach_image"} {
		if !seen[want] {
			t.Fatalf("缺少工具 %s", want)
		}
	}
}

func TestInvokeToolRoundTrip(t *testing.T) {
	defs := newToolDefRepo(t)
	ctx := context.Background()

	// create_task → 出参是 taskOut JSON（id/title 可读回）
	out, err := InvokeTool(ctx, defs, "create_task", json.RawMessage(`{"title":"写周报","priority":3}`))
	if err != nil {
		t.Fatalf("create_task 失败: %v", err)
	}
	var task struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(out, &task); err != nil {
		t.Fatalf("出参不是合法 JSON: %v", err)
	}
	if task.ID == "" || task.Title != "写周报" {
		t.Fatalf("出参字段不对: %+v", task)
	}

	// list_tasks 能查到刚建的任务
	out, err = InvokeTool(ctx, defs, "list_tasks", json.RawMessage(`{"limit":10}`))
	if err != nil {
		t.Fatalf("list_tasks 失败: %v", err)
	}
	if !strings.Contains(string(out), "写周报") {
		t.Fatalf("列表应含新任务: %s", out)
	}

	// complete_task 用真实 id 走通
	out, err = InvokeTool(ctx, defs, "complete_task", json.RawMessage(`{"id":"`+task.ID+`"}`))
	if err != nil {
		t.Fatalf("complete_task 失败: %v", err)
	}
	var done struct {
		Status int `json:"status"`
	}
	_ = json.Unmarshal(out, &done)
	if done.Status != 2 {
		t.Fatalf("完成后 status 应为 2: %s", out)
	}
}

func TestInvokeToolErrorClassification(t *testing.T) {
	defs := newToolDefRepo(t)
	ctx := context.Background()

	// 参数错误 → *jsonrpc.Error（-32602），stdio 与进程内同口径
	_, err := InvokeTool(ctx, defs, "create_task", json.RawMessage(`{"priority":9}`))
	var protoErr *jsonrpc.Error
	if !errors.As(err, &protoErr) || protoErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("参数错误应是 -32602: %v", err)
	}

	// 业务错误（id 不存在）→ 普通错误，不是协议错误
	_, err = InvokeTool(ctx, defs, "complete_task", json.RawMessage(`{"id":"不存在"}`))
	if err == nil || errors.As(err, &protoErr) {
		t.Fatalf("业务错误不应是 *jsonrpc.Error: %v", err)
	}

	// 未知工具 → 协议错误
	_, err = InvokeTool(ctx, defs, "no_such_tool", nil)
	if !errors.As(err, &protoErr) || protoErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("未知工具应是 -32602: %v", err)
	}
}

// TestToolDefAnnotations（2026-12-16 R1）：ToolDef 层的注解断言——GUI 内 AI
// 引擎（app/ai）消费 BuildToolDefs 的同一份定义，注解随定义走、直调不受影响。
func TestToolDefAnnotations(t *testing.T) {
	defs := newToolDefRepo(t)
	byName := map[string]*ToolDef{}
	for _, def := range defs {
		byName[def.Name] = def
	}

	readOnly := []string{"list_tasks", "list_comments", "list_fields", "get_stats"}
	for _, name := range readOnly {
		def := byName[name]
		if def.Annotations == nil || !def.Annotations.ReadOnlyHint {
			t.Fatalf("%s 应带 ReadOnlyHint=true", name)
		}
	}
	destructive := []string{"remove_task", "remove_field", "remove_image", "remove_file"}
	for _, name := range destructive {
		def := byName[name]
		if def.Annotations == nil || def.Annotations.DestructiveHint == nil || !*def.Annotations.DestructiveHint {
			t.Fatalf("%s 应带 DestructiveHint=true", name)
		}
	}
	// 普通写操作不带注解（中性），GUI 直调路径零变化
	for _, name := range []string{"create_task", "update_task", "add_comment", "batch_create"} {
		if def := byName[name]; def.Annotations != nil {
			t.Fatalf("%s 不应带注解", name)
		}
	}
}
