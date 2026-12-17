// 笔记 MCP 工具测试：BuildToolDefs / InvokeTool 走完整校验与协议错误分类，
// 临时库 + 临时数据目录，不碰真实数据。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"todo-mcp/app/store"
)

func newNoteToolDefs(t *testing.T) []*ToolDef {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("APPDATA", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	if err := store.SetDataLocation(""); err != nil {
		t.Fatalf("清理存储位置指针失败: %v", err)
	}
	t.Cleanup(func() { _ = store.SetDataLocation("") })
	return newToolDefRepo(t)
}

func TestNoteToolsLifecycle(t *testing.T) {
	defs := newNoteToolDefs(t)
	ctx := context.Background()

	// create_note → 返回元数据
	out, err := InvokeTool(ctx, defs, "create_note", json.RawMessage(`{"name":"测试笔记","content":"# 标题\n正文"}`))
	if err != nil {
		t.Fatalf("create_note 失败: %v", err)
	}
	var created store.NoteEntry
	if err := json.Unmarshal(out, &created); err != nil || created.Name != "测试笔记" {
		t.Fatalf("create_note 出参不对: %s err=%v", out, err)
	}

	// 重复创建 → 业务错误（isError 语义由服务层包装）
	if _, err := InvokeTool(ctx, defs, "create_note", json.RawMessage(`{"name":"测试笔记"}`)); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("重复创建应报业务错误，实际 %v", err)
	}

	// list_notes
	out, err = InvokeTool(ctx, defs, "list_notes", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("list_notes 失败: %v", err)
	}
	var tree store.NoteTree
	if err := json.Unmarshal(out, &tree); err != nil || len(tree.Notes) != 1 {
		t.Fatalf("list_notes 出参不对: %s err=%v", out, err)
	}

	// get_note
	out, err = InvokeTool(ctx, defs, "get_note", json.RawMessage(`{"name":"测试笔记"}`))
	if err != nil {
		t.Fatalf("get_note 失败: %v", err)
	}
	var got struct {
		Folder  string `json:"folder"`
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(out, &got); err != nil || got.Content != "# 标题\n正文" {
		t.Fatalf("get_note 出参不对: %s err=%v", out, err)
	}

	// search_notes（按正文）
	out, err = InvokeTool(ctx, defs, "search_notes", json.RawMessage(`{"query":"标题"}`))
	if err != nil {
		t.Fatalf("search_notes 失败: %v", err)
	}
	var searched struct {
		Notes []store.NoteEntry `json:"notes"`
	}
	if err := json.Unmarshal(out, &searched); err != nil || len(searched.Notes) != 1 {
		t.Fatalf("search_notes 出参不对: %s err=%v", out, err)
	}

	// update_note：改内容 + 改名 + 移动目录
	out, err = InvokeTool(ctx, defs, "update_note", json.RawMessage(`{"name":"测试笔记","content":"新正文","new_name":"改名","new_folder":"资料"}`))
	if err != nil {
		t.Fatalf("update_note 失败: %v", err)
	}
	if err := json.Unmarshal(out, &got); err != nil || got.Name != "改名" || got.Folder != "资料" || got.Content != "新正文" {
		t.Fatalf("update_note 出参不对: %s err=%v", out, err)
	}

	// update_note：仅移动回根目录（new_folder 空串）
	out, err = InvokeTool(ctx, defs, "update_note", json.RawMessage(`{"folder":"资料","name":"改名","new_folder":""}`))
	if err != nil {
		t.Fatalf("移回根目录失败: %v", err)
	}
	if err := json.Unmarshal(out, &got); err != nil || got.Folder != "" || got.Content != "新正文" {
		t.Fatalf("移回根目录出参不对: %s err=%v", out, err)
	}

	// remove_note
	if _, err := InvokeTool(ctx, defs, "remove_note", json.RawMessage(`{"name":"改名"}`)); err != nil {
		t.Fatalf("remove_note 失败: %v", err)
	}
	if _, err := InvokeTool(ctx, defs, "get_note", json.RawMessage(`{"name":"改名"}`)); err == nil {
		t.Fatalf("删除后读取应报错")
	}
}

func TestNoteToolsValidationErrors(t *testing.T) {
	defs := newNoteToolDefs(t)
	ctx := context.Background()

	// 参数校验错误 → JSON-RPC -32602
	cases := []struct {
		tool string
		args string
	}{
		{"create_note", `{}`},
		{"create_note", `{"name":"  "}`},
		{"get_note", `{}`},
		{"update_note", `{}`},
		{"remove_note", `{"name":""}`},
		{"search_notes", `{"query":"  "}`},
		{"create_note", `{"name":"x","unknown":1}`},
	}
	for _, c := range cases {
		_, err := InvokeTool(ctx, defs, c.tool, json.RawMessage(c.args))
		var protoErr *jsonrpc.Error
		if err == nil || !asJSONRPCError(err, &protoErr) || protoErr.Code != jsonrpc.CodeInvalidParams {
			t.Fatalf("%s %s 应返回 -32602，实际 %v", c.tool, c.args, err)
		}
	}

	// 业务错误（不存在的笔记）不是协议错误
	if _, err := InvokeTool(ctx, defs, "get_note", json.RawMessage(`{"name":"不存在"}`)); err == nil {
		t.Fatalf("读取不存在的笔记应报业务错误")
	} else {
		var protoErr *jsonrpc.Error
		if asJSONRPCError(err, &protoErr) {
			t.Fatalf("业务错误不应是 JSON-RPC 协议错误: %v", err)
		}
	}

	// 目录/文件名非法由 store 拒绝
	if _, err := InvokeTool(ctx, defs, "create_note", json.RawMessage(`{"folder":"../x","name":"a"}`)); err == nil {
		t.Fatalf("非法文件夹应被拒绝")
	}
}

func asJSONRPCError(err error, target **jsonrpc.Error) bool {
	for err != nil {
		if e, ok := err.(*jsonrpc.Error); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TestNoteToolsUseTempNotesDir 确认工具落在临时数据目录的 notes/ 下（不碰真实数据）。
func TestNoteToolsUseTempNotesDir(t *testing.T) {
	defs := newNoteToolDefs(t)
	ctx := context.Background()
	if _, err := InvokeTool(ctx, defs, "create_note", json.RawMessage(`{"name":"临时","content":"x"}`)); err != nil {
		t.Fatalf("create_note 失败: %v", err)
	}
	root, err := store.DataDir()
	if err != nil {
		t.Fatalf("读取数据目录失败: %v", err)
	}
	path := filepath.Join(root, "notes", "临时.md")
	if _, err := InvokeTool(ctx, defs, "get_note", json.RawMessage(fmt.Sprintf(`{"name":"%s"}`, "临时"))); err != nil {
		t.Fatalf("文件应位于临时数据目录 %s: %v", path, err)
	}
}
