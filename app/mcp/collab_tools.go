// 协作工具（2026-12-08 v0.3.0「AI 协作回路」）：任务动态与任务统计。
// add_comment / list_comments 让 worker 的进度、结论、阻塞原因落成任务动态，
// GUI 详情抽屉时间线可见；get_stats 把仪表盘口径的概览给 AI，省去全量拉列表。
package mcp

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"todo-mcp/app/store"
)

// defaultCommentAuthor 是 add_comment 未传 author 时的来源角色名。
const defaultCommentAuthor = "AI"

const addCommentSchema = `{
  "type": "object",
  "properties": {
    "id":     { "type": "string", "description": "任务 id（必填）" },
    "body":   { "type": "string", "minLength": 1, "maxLength": 2000, "description": "动态内容（必填）：进度、结论、阻塞原因等；GUI 详情抽屉的时间线可见" },
    "author": { "type": "string", "maxLength": 100, "description": "来源角色名（可选，缺省 AI）：显示在动态时间线的每条开头" }
  },
  "required": ["id", "body"],
  "additionalProperties": false
}`

// listCommentsSchema 复用 idSchema 的形状（id 必填）；描述在注册处给出。
const listCommentsSchema = idSchema

// getStatsSchema 无参数；additionalProperties=false 让误传的参数被协议层拒绝。
const getStatsSchema = `{
  "type": "object",
  "additionalProperties": false
}`

// registerCollabTools 注册任务动态与统计工具（任务 19 个工具的最后三个）。
func registerCollabTools(server *mcp.Server, repo *store.TaskRepo) {
	addTypedTool(server, "add_comment",
		"为任务追加一条动态（评论）：进度、结论、阻塞原因等；GUI 详情抽屉时间线可见",
		addCommentSchema, addCommentSchema,
		func(in addCommentInput) error {
			if blankTitle(in.Body) {
				return invalidParams("动态内容不能为空白")
			}
			if tooLong(in.Body, store.MaxCommentBodyRunes) {
				return invalidParams("动态内容不能超过 %d 字符", store.MaxCommentBodyRunes)
			}
			if in.Author != nil && tooLong(*in.Author, store.MaxCommentAuthorRunes) {
				return invalidParams("来源角色不能超过 %d 字符", store.MaxCommentAuthorRunes)
			}
			return nil
		},
		func(_ context.Context, in addCommentInput) (commentOut, error) {
			author := defaultCommentAuthor
			if in.Author != nil {
				author = *in.Author
			}
			comment, err := repo.AddComment(in.ID, store.CommentSourceMCP, author, in.Body)
			if err != nil {
				return commentOut{}, businessError("添加动态失败", err)
			}
			return newCommentOut(comment), nil
		})

	addTypedTool(server, "list_comments",
		"按创建先后返回任务的全部动态（AI 进度回报与人的评论，升序）",
		listCommentsSchema, listCommentsSchema,
		nil,
		func(_ context.Context, in idInput) (listCommentsOut, error) {
			if exists, err := repo.HasTask(in.ID); err != nil {
				return listCommentsOut{}, businessError("查询动态失败", err)
			} else if !exists {
				return listCommentsOut{}, businessError("查询动态失败", store.ErrNotFound)
			}
			comments, err := repo.Comments(in.ID)
			if err != nil {
				return listCommentsOut{}, businessError("查询动态失败", err)
			}
			return listCommentsOut{Comments: newCommentOuts(comments)}, nil
		})

	addTypedTool(server, "get_stats",
		"任务概览统计：总数/进行中/已完成/逾期/今天到期/已归档/优先级分布（未归档为总口径，与 GUI 仪表盘一致）",
		getStatsSchema, getStatsSchema,
		nil,
		func(_ context.Context, _ struct{}) (statsOut, error) {
			stats, err := repo.Stats(time.Now())
			if err != nil {
				return statsOut{}, businessError("统计任务失败", err)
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
			return out, nil
		})
}
