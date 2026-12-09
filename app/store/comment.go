// 任务动态（2026-12-08 v0.3.0「AI 协作回路」，schema v8）：task_comments 评论表。
// AI 客户端经 MCP add_comment 把进度、结论、阻塞原因写成任务动态，GUI 详情
// 抽屉时间线展示，人也可以在抽屉里回评——协调过程进应用，不再散落在外部通道。
package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 动态来源（source 列的合法值，CHECK 同口径）。
const (
	CommentSourceGUI = "gui"
	CommentSourceMCP = "mcp"
)

// 动态内容与作者的应用层长度上限（与 MCP schema 的 maxLength 一致；
// schema 只是给 agent 的文档提示，这里才是权威校验）。
const (
	MaxCommentBodyRunes   = 2000
	MaxCommentAuthorRunes = 100
)

// TaskComment 是 task_comments 表的存储层模型；时间为 UTC epoch 毫秒。
type TaskComment struct {
	ID        string
	TaskID    string
	Author    string // 来源角色展示名：GUI 固定「我」；MCP 为 author 参数（缺省 AI）
	Source    string // gui | mcp
	Body      string
	CreatedAt int64
}

const commentColumns = `id, task_id, author, source, body, created_at`

func scanComment(row scanner) (*TaskComment, error) {
	comment := &TaskComment{}
	if err := row.Scan(&comment.ID, &comment.TaskID, &comment.Author, &comment.Source, &comment.Body, &comment.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return comment, nil
}

// validateCommentBody 校验动态内容：非空白、≤2000 字符。
func validateCommentBody(body string) (string, error) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "", fmt.Errorf("动态内容不能为空白")
	}
	if len([]rune(trimmed)) > MaxCommentBodyRunes {
		return "", fmt.Errorf("动态内容不能超过 %d 字符", MaxCommentBodyRunes)
	}
	return trimmed, nil
}

// validateCommentAuthor 校验来源角色名：非空白、≤100 字符（调用方决定缺省值：
// MCP 层缺省 AI，GUI 层传「我」，store 不替调用方选）。
func validateCommentAuthor(author string) (string, error) {
	trimmed := strings.TrimSpace(author)
	if trimmed == "" {
		return "", fmt.Errorf("动态来源角色不能为空白")
	}
	if len([]rune(trimmed)) > MaxCommentAuthorRunes {
		return "", fmt.Errorf("动态来源角色不能超过 %d 字符", MaxCommentAuthorRunes)
	}
	return trimmed, nil
}

// HasTask 报告任务是否存在（轻量存在性检查：写入动态前校验、读取动态时
// 对错误 id 给出与 complete_task 一致的「未找到任务」口径）。
func (r *TaskRepo) HasTask(id string) (bool, error) {
	var exists int
	if err := r.db.QueryRow(`SELECT 1 FROM tasks WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// AddComment 为任务追加一条动态。任务不存在时返回 ErrNotFound 中文错误
// （task_id 无外键，先查后插给出与 Get 一致的口径）；内容空白/超长报中文校验错。
func (r *TaskRepo) AddComment(taskID, source, author, body string) (*TaskComment, error) {
	if source != CommentSourceGUI && source != CommentSourceMCP {
		return nil, fmt.Errorf("动态来源只能是 gui 或 mcp")
	}
	body, err := validateCommentBody(body)
	if err != nil {
		return nil, err
	}
	author, err = validateCommentAuthor(author)
	if err != nil {
		return nil, err
	}
	if exists, err := r.HasTask(taskID); err != nil {
		return nil, err
	} else if !exists {
		return nil, notFound(taskID)
	}
	identifier, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("生成 UUIDv7 失败: %w", err)
	}
	now := time.Now().UnixMilli()
	if _, err := r.db.Exec(
		`INSERT INTO task_comments (id, task_id, author, source, body, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		identifier.String(), taskID, author, source, body, now,
	); err != nil {
		return nil, fmt.Errorf("写入任务动态失败: %w", err)
	}
	return &TaskComment{
		ID:        identifier.String(),
		TaskID:    taskID,
		Author:    author,
		Source:    source,
		Body:      body,
		CreatedAt: now,
	}, nil
}

// Comments 按创建先后返回任务全部动态（升序；同毫秒按 id 字典序，UUIDv7
// 同毫秒仍单调，顺序稳定）。任务不存在时返回空切片（时间线语义：无动态
// 与任务不存在对时间线是同一回事；任务存在性由调用方经 Get 判定）。
func (r *TaskRepo) Comments(taskID string) ([]*TaskComment, error) {
	rows, err := r.db.Query(
		`SELECT `+commentColumns+` FROM task_comments WHERE task_id = ? ORDER BY created_at ASC, id ASC`,
		taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	comments := make([]*TaskComment, 0)
	for rows.Next() {
		comment, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		comments = append(comments, comment)
	}
	return comments, rows.Err()
}

// removeTaskComments 删除任务的全部动态（Remove 的级联步骤，事务内执行）。
func (r *TaskRepo) removeTaskComments(tx *sql.Tx, taskID string) error {
	if _, err := tx.Exec(`DELETE FROM task_comments WHERE task_id = ?`, taskID); err != nil {
		return fmt.Errorf("删除任务动态失败: %w", err)
	}
	return nil
}

// loadCommentCounts 批量补全任务的动态条数（loadDetailsFor 的一步）。
// 只取条数不取正文：列表徽标（评 N）需要计数，时间线正文按需经 Comments 取。
func (r *TaskRepo) loadCommentCounts(tx queryer, tasks []*Task) error {
	if len(tasks) == 0 {
		return nil
	}
	ids := make([]any, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.ID)
	}
	placeholders := bytes.Repeat([]byte("?,"), len(ids))
	rows, err := tx.Query(
		`SELECT task_id, COUNT(*) FROM task_comments WHERE task_id IN (`+string(placeholders[:len(placeholders)-1])+`) GROUP BY task_id`,
		ids...,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := make(map[string]*Task, len(tasks))
	for _, task := range tasks {
		index[task.ID] = task
	}
	for rows.Next() {
		var taskID string
		var count int
		if err := rows.Scan(&taskID, &count); err != nil {
			return err
		}
		if task := index[taskID]; task != nil {
			task.CommentCount = count
		}
	}
	return rows.Err()
}
