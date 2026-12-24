// Package mcp 实现 MCP stdio 模式（design-viva.md §6/§8.1）。
//
// stdout 是 JSON-RPC 协议通道，本包日志一律走 stderr；不调用任何 GUI API。
package mcp

import (
	"context"
	"log"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"todo-mcp/app/store"
)

// serverVersion 是 MCP server 对外版本口径（initialize 返回）。与 GUI 应用
// 版本同步维护：发布 vX.Y.Z 时此处一并更新（独立常量，不引 GUI 包）。
const serverVersion = "v0.9.3"

// Run 启动 stdio MCP server，返回进程退出码。
// 进程生命周期由宿主 agent 管理：stdin EOF → Run 返回 → 进程退出。
func Run() int {
	logger := log.New(os.Stderr, "[todo-mcp] ", log.LstdFlags)

	db, err := store.Open()
	if err != nil {
		logger.Printf("打开数据库失败: %v", err)
		return 1
	}
	defer db.Close()

	server := mcp.NewServer(&mcp.Implementation{Name: "todo", Version: serverVersion}, nil)
	registerTools(server, store.NewTaskRepo(db))
	registerCollabPrompt(server)
	registerOverviewResource(server, store.NewTaskRepo(db))

	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		logger.Printf("MCP 服务异常退出: %v", err)
		return 1
	}
	return 0
}
