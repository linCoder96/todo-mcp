// 协作引导与只读资源（2026-12-16 R2/R3，MCP 协作协议增强）：
// - registerCollabPrompt：注册「协作回路」prompt——把认领→进度→交回的散工具
//   串成一条开箱即用的协作指引，纯提示、零语义变更；
// - registerOverviewResource：只读资源 todo://overview，返回与 get_stats
//   同口径的统计 JSON，客户端零配置拿到任务概览。
// 两者都只挂在 stdio server（MCP 模式装配，mcp.go Run）；GUI 内 AI 引擎走
// BuildToolDefs 的 24 工具口径，不受影响（对外口径：24 工具另加 1 prompt / 1 资源）。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"todo-mcp/app/store"
)

// overviewURI 是只读资源的固定 URI；todo:// scheme 表示应用内逻辑资源。
const overviewURI = "todo://overview"

// collaborationPromptText 是「协作回路」指引正文：引导 AI 按既定顺序使用
// 现有工具完成一轮协作。只描述工具组合方式，不改变任何工具语义。
const collaborationPromptText = `你是待办应用 todo-mcp 的协作助手。与用户协作时遵循以下回路：

1. 概览先行：先调 get_stats 看任务全貌（总数/进行中/逾期/今天到期/优先级分布），再决定下一步；需要细节时用 list_tasks 按条件筛选，不要全量拉取。
2. 认领：开始处理某条任务前调 start_task（status→1 进行中），让用户在 GUI 上能看到它在「进行中」。
3. 记进度：工作过程中用 add_comment 把关键进度、结论、阻塞原因写成任务动态（GUI 详情抽屉时间线可见）；完成或受阻时务必写一条结论。
4. 交回：做完调 complete_task 标记完成；发现做错了用 reopen_task 撤销。
5. 谨慎删除：remove_task / remove_field / remove_image / remove_file 是物理删除不可恢复（删除父任务还会级联删子任务）——执行前必须向用户确认，确认后再动手。
6. 先查再答：回答任何「有哪些任务/什么状态」类问题前，先用查询工具核实，不要凭记忆编造。`

// registerCollabPrompt 把协作回路 prompt 挂到 server。无参数模板：
// 内容固定，客户端 prompts/get 直接取全文。
func registerCollabPrompt(server *mcp.Server) {
	server.AddPrompt(&mcp.Prompt{
		Name:        "collaboration-loop",
		Title:       "协作回路指引",
		Description: "待办协作的开箱即用指引：概览→认领→记进度→交回，删除前确认，先查再答。",
	}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{
			Description: "todo-mcp 协作回路：概览 → 认领 → 记进度 → 交回",
			Messages: []*mcp.PromptMessage{
				{
					Role:    "user",
					Content: &mcp.TextContent{Text: collaborationPromptText},
				},
			},
		}, nil
	})
}

// registerOverviewResource 把只读资源 todo://overview 挂到 server：
// 出参复用 get_stats 的 statsOut 序列化（同一 struct，口径天然一致）。
func registerOverviewResource(server *mcp.Server, repo *store.TaskRepo) {
	server.AddResource(&mcp.Resource{
		URI:         overviewURI,
		Name:        "任务概览",
		Description: "任务统计概览（总数/进行中/已完成/逾期/今天到期/已归档/优先级分布），与 get_stats 工具同口径。",
		MIMEType:    "application/json",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		stats, err := repo.Stats(time.Now())
		if err != nil {
			return nil, fmt.Errorf("统计任务失败: %w", err)
		}
		out := statsOut{
			Total:     stats.Total,
			Active:    stats.Active,
			Completed: stats.Completed,
			Overdue:   stats.Overdue,
			DueToday:  stats.DueToday,
			Archived:  stats.Archived,
			ByPriority: map[string]int{
				"none":   stats.ByPriority[0],
				"low":    stats.ByPriority[1],
				"medium": stats.ByPriority[2],
				"high":   stats.ByPriority[3],
			},
		}
		data, err := json.Marshal(out)
		if err != nil {
			return nil, fmt.Errorf("序列化概览失败: %w", err)
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      overviewURI,
				MIMEType: "application/json",
				Text:     string(data),
			}},
		}, nil
	})
}
