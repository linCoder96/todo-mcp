// MCP 协作增强（2026-12-16 R1 注解 / R2 prompt / R3 资源）集成测试：
// 经 SDK 内存传输走完整 stdio 通路（server.Connect + client.Connect），
// 验证注解透传、prompt 可取、资源可读、与 get_stats 出参同口径。
// 临时库，不碰真实数据。
package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"todo-mcp/app/store"
)

// newIntegrationSessions 搭一套「真 server + 真客户端」内存会话：
// server 侧按 mcp.go Run 的装配顺序注册工具 + prompt + 资源。
func newIntegrationSessions(t *testing.T) (*mcp.ClientSession, *store.TaskRepo) {
	t.Helper()
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.NewTaskRepo(db)

	server := mcp.NewServer(&mcp.Implementation{Name: "todo", Version: serverVersion}, nil)
	registerTools(server, repo)
	registerCollabPrompt(server)
	registerOverviewResource(server, repo)

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0.0.0"}, nil)
	t1, t2 := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatalf("server.Connect 失败: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client.Connect 失败: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession, repo
}

// TestToolAnnotationsWire 断言注解经 tools/list 透传：
// 查询类只读、删除类破坏性，其余工具无注解（对外 schema 与改前一致）。
func TestToolAnnotationsWire(t *testing.T) {
	cs, _ := newIntegrationSessions(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list 失败: %v", err)
	}
	if len(res.Tools) != 24 {
		t.Fatalf("应有 24 个工具，实际 %d", len(res.Tools))
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}

	readOnly := []string{"list_tasks", "list_comments", "list_fields", "get_stats"}
	for _, name := range readOnly {
		tool := byName[name]
		if tool == nil {
			t.Fatalf("缺少工具 %s", name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s 应带 ReadOnlyHint=true，实际 %+v", name, tool.Annotations)
		}
		if tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
			t.Fatalf("%s 不应标破坏性", name)
		}
	}

	destructive := []string{"remove_task", "remove_field", "remove_image", "remove_file"}
	for _, name := range destructive {
		tool := byName[name]
		if tool == nil {
			t.Fatalf("缺少工具 %s", name)
		}
		if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
			t.Fatalf("%s 应带 DestructiveHint=true，实际 %+v", name, tool.Annotations)
		}
		if tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s 不应标只读", name)
		}
	}

	// 写入类工具（create/update/start/complete/attach/batch）不应带任何注解：
	// 注解只给「查询」与「删除」两端，普通写操作保持中性。
	for _, name := range []string{"create_task", "update_task", "complete_task", "start_task",
		"attach_image", "attach_file", "batch_create", "add_comment"} {
		tool := byName[name]
		if tool == nil {
			t.Fatalf("缺少工具 %s", name)
		}
		if tool.Annotations != nil {
			t.Fatalf("%s 不应带注解，实际 %+v", name, tool.Annotations)
		}
	}
}

// TestCollaborationPromptWire 断言 prompts/list 可见、prompts/get 取回的
// 指引覆盖「概览→认领→进度→交回→删除确认」五个关键环节。
func TestCollaborationPromptWire(t *testing.T) {
	cs, _ := newIntegrationSessions(t)
	ctx := context.Background()

	list, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("prompts/list 失败: %v", err)
	}
	if len(list.Prompts) != 1 || list.Prompts[0].Name != "collaboration-loop" {
		t.Fatalf("应有且仅有 collaboration-loop prompt，实际 %+v", list.Prompts)
	}

	got, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "collaboration-loop"})
	if err != nil {
		t.Fatalf("prompts/get 失败: %v", err)
	}
	if len(got.Messages) != 1 {
		t.Fatalf("应返回 1 条消息，实际 %d", len(got.Messages))
	}
	text, ok := got.Messages[0].Content.(*mcp.TextContent)
	if !ok {
		t.Fatalf("消息内容应是文本，实际 %T", got.Messages[0].Content)
	}
	for _, keyword := range []string{"get_stats", "start_task", "add_comment", "complete_task", "remove_task"} {
		if !strings.Contains(text.Text, keyword) {
			t.Fatalf("指引缺少 %s 环节：%s", keyword, text.Text)
		}
	}
}

// TestOverviewResourceWire 断言 todo://overview 可读，且出参与 get_stats
// 完全一致（同一 statsOut 序列化的口径一致性）。
func TestOverviewResourceWire(t *testing.T) {
	cs, repo := newIntegrationSessions(t)
	ctx := context.Background()

	// 造一条已知数据：1 条进行中、高优先级任务
	if _, err := repo.Create(store.TaskInput{Title: "概览样本", Priority: 3}); err != nil {
		t.Fatalf("造数失败: %v", err)
	}

	res, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("resources/list 失败: %v", err)
	}
	if len(res.Resources) != 1 || res.Resources[0].URI != overviewURI {
		t.Fatalf("应有且仅有 %s，实际 %+v", overviewURI, res.Resources)
	}

	read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: overviewURI})
	if err != nil {
		t.Fatalf("resources/read 失败: %v", err)
	}
	if len(read.Contents) != 1 {
		t.Fatalf("应返回 1 份内容，实际 %d", len(read.Contents))
	}
	text := read.Contents[0].Text
	if read.Contents[0].MIMEType != "application/json" {
		t.Fatalf("MIME 应是 application/json，实际 %s", read.Contents[0].MIMEType)
	}

	var overview statsOut
	if err := json.Unmarshal([]byte(text), &overview); err != nil {
		t.Fatalf("概览不是合法 JSON: %v", err)
	}
	if overview.Total != 1 || overview.Active != 1 {
		t.Fatalf("概览数值不对: %s", text)
	}

	// 与 get_stats 工具出参逐字节对比（同口径铁证）
	call, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_stats"})
	if err != nil {
		t.Fatalf("get_stats 失败: %v", err)
	}
	if call.StructuredContent == nil {
		t.Fatalf("get_stats 应有 structuredContent")
	}
	// SDK 把 structuredContent 反序列化为 map[string]any；直接比对象即可
	viaTool, ok := call.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structuredContent 应是对象，实际 %T", call.StructuredContent)
	}
	var viaResource map[string]any
	if err := json.Unmarshal([]byte(text), &viaResource); err != nil {
		t.Fatalf("概览出参不是合法 JSON: %v", err)
	}
	toolJSON, _ := json.Marshal(viaTool)
	resJSON, _ := json.Marshal(viaResource)
	if string(toolJSON) != string(resJSON) {
		t.Fatalf("资源与 get_stats 出参不一致:\n资源: %s\n工具: %s", resJSON, toolJSON)
	}
}
