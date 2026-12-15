// GUI 内置 AI 的多轮对话持久化（2026-12-10，ai_sessions / ai_messages 表，
// v11 迁移）。会话与消息只由 GUI 侧 AI 引擎经 TaskService 读写；MCP 模式
// 不启动 AI，不碰这两张表。删除会话在应用层事务里级联删消息（无外键口径，
// 与 tasks/values 系列一致）。
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 消息角色（ai_messages.role 取值）。tool 消息承载某次工具调用的结果，
// 以 ToolCallID 关联 assistant 消息 ToolCallsJSON 里的一次调用。
const (
	AIRoleUser      = "user"
	AIRoleAssistant = "assistant"
	AIRoleTool      = "tool"
)

const (
	maxAISessionTitleLen   = 200
	maxAIMessageContentLen = 200000 // 工具结果（如 list_tasks 全量 JSON）可能很大，放宽到 20 万字符
)

// AISession 是一个多轮对话会话。UpdatedAt 是最后一次追加消息的时间，
// 会话列表按它倒序（最近活跃在前）；重命名不刷新它。
type AISession struct {
	ID        string
	Title     string
	CreatedAt int64
	UpdatedAt int64
}

// AIMessage 是会话里的一条消息。ToolCallsJSON / ToolCallID / ToolName 按
// 角色各取所需：assistant 只可能带 ToolCallsJSON，tool 只带后两者。
// DurationMs 是该消息对应生成的毫秒耗时：assistant 记整轮生成，tool 记该次
// 工具执行；user 消息与存量消息为 nil（前端按「无耗时」隐藏）。
// AttachmentsJSON 是 user 消息的附件元数据数组 JSON（2026-12-15 v18，可空）。
type AIMessage struct {
	ID              string
	SessionID       string
	Role            string
	Content         string
	ToolCallsJSON   string // assistant：发起的工具调用 JSON 数组（可空）
	ToolCallID      string // tool：对应的调用 id
	ToolName        string // tool：被调用的工具名
	AttachmentsJSON string // user：附件元数据 JSON 数组（可空）
	CreatedAt       int64
	DurationMs      *int64
}

// AIMessageInput 是 AppendMessage 的入参（SessionID/ID/时间戳由 DAO 生成）。
type AIMessageInput struct {
	Role            string
	Content         string
	ToolCallsJSON   string
	ToolCallID      string
	ToolName        string
	AttachmentsJSON string
	DurationMs      *int64 // nil = 不记耗时（user 消息或无需计时）
}

// CreateSession 新建会话：标题空白时取「新会话」，超长截断（不报错，
// 标题本就可由前端从首条消息推导）。
func (r *TaskRepo) CreateSession(title string) (*AISession, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "新会话"
	}
	if len(title) > maxAISessionTitleLen {
		title = title[:maxAISessionTitleLen]
	}
	identifier, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("生成 UUIDv7 失败: %w", err)
	}
	now := time.Now().UnixMilli()
	_, err = r.db.ExecContext(context.Background(),
		`INSERT INTO ai_sessions (id, title, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		identifier.String(), title, now, now)
	if err != nil {
		return nil, fmt.Errorf("创建 AI 会话失败: %w", err)
	}
	return &AISession{ID: identifier.String(), Title: title, CreatedAt: now, UpdatedAt: now}, nil
}

// ListSessions 全部会话，最近活跃在前。
func (r *TaskRepo) ListSessions() ([]*AISession, error) {
	rows, err := r.db.Query(`SELECT id, title, created_at, updated_at FROM ai_sessions ORDER BY updated_at DESC, created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("查询 AI 会话列表失败: %w", err)
	}
	defer rows.Close()
	var out []*AISession
	for rows.Next() {
		var s AISession
		if err := rows.Scan(&s.ID, &s.Title, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读取 AI 会话失败: %w", err)
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}

// RenameSession 重命名会话（只改标题，不刷新 updated_at——改名不该把会话
// 顶到列表最前）。会话不存在时报错。
func (r *TaskRepo) RenameSession(id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("AI 会话标题不能为空")
	}
	if len(title) > maxAISessionTitleLen {
		title = title[:maxAISessionTitleLen]
	}
	res, err := r.db.ExecContext(context.Background(),
		`UPDATE ai_sessions SET title = ? WHERE id = ?`, title, id)
	if err != nil {
		return fmt.Errorf("重命名 AI 会话失败: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("未找到 AI 会话 %s", id)
	}
	return nil
}

// DeleteSession 删除会话并在同一事务里级联删除其全部消息。会话不存在时报错，
// 不做幂等静默（误删两次应当被看见）。
func (r *TaskRepo) DeleteSession(id string) error {
	tx, err := r.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM ai_sessions WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("删除 AI 会话失败: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("未找到 AI 会话 %s", id)
	}
	if _, err := tx.Exec(`DELETE FROM ai_messages WHERE session_id = ?`, id); err != nil {
		return fmt.Errorf("删除 AI 会话消息失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 AI 会话删除失败: %w", err)
	}
	// 消息已删，附件目录随手清理；失败静默（孤儿文件只占磁盘，不影响正确性）。
	_ = r.RemoveChatSessionFiles(id)
	return nil
}

// AppendMessage 向会话追加一条消息（同一事务里刷新会话的 updated_at）。
// 校验：角色枚举、tool 消息必须带调用 id 与工具名、assistant 的
// ToolCallsJSON 必须是合法 JSON（数组交由上层语义保证）。
func (r *TaskRepo) AppendMessage(sessionID string, in AIMessageInput) (*AIMessage, error) {
	switch in.Role {
	case AIRoleUser, AIRoleAssistant:
	case AIRoleTool:
		if strings.TrimSpace(in.ToolCallID) == "" || strings.TrimSpace(in.ToolName) == "" {
			return nil, fmt.Errorf("tool 消息必须带调用 id 与工具名")
		}
	default:
		return nil, fmt.Errorf("AI 消息角色必须是 user / assistant / tool 之一")
	}
	if len(in.Content) > maxAIMessageContentLen {
		return nil, fmt.Errorf("AI 消息内容不能超过 %d 字符", maxAIMessageContentLen)
	}
	if in.ToolCallsJSON != "" {
		var calls any
		if err := json.Unmarshal([]byte(in.ToolCallsJSON), &calls); err != nil {
			return nil, fmt.Errorf("tool_calls_json 不是合法 JSON: %w", err)
		}
	}
	if in.AttachmentsJSON != "" {
		var list any
		if err := json.Unmarshal([]byte(in.AttachmentsJSON), &list); err != nil {
			return nil, fmt.Errorf("attachments_json 不是合法 JSON: %w", err)
		}
	}

	identifier, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("生成 UUIDv7 失败: %w", err)
	}
	now := time.Now().UnixMilli()
	tx, err := r.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists string
	err = tx.QueryRow(`SELECT id FROM ai_sessions WHERE id = ?`, sessionID).Scan(&exists)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("未找到 AI 会话 %s", sessionID)
	}
	if err != nil {
		return nil, fmt.Errorf("查询 AI 会话失败: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO ai_messages (id, session_id, role, content, tool_calls_json, tool_call_id, tool_name, attachments_json, created_at, duration_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		identifier.String(), sessionID, in.Role, in.Content,
		emptyToNil(in.ToolCallsJSON), emptyToNil(in.ToolCallID), emptyToNil(in.ToolName),
		emptyToNil(in.AttachmentsJSON), now,
		in.DurationMs,
	); err != nil {
		return nil, fmt.Errorf("写入 AI 消息失败: %w", err)
	}
	if _, err := tx.Exec(`UPDATE ai_sessions SET updated_at = ? WHERE id = ?`, now, sessionID); err != nil {
		return nil, fmt.Errorf("刷新 AI 会话时间失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交 AI 消息写入失败: %w", err)
	}
	return &AIMessage{
		ID: identifier.String(), SessionID: sessionID, Role: in.Role, Content: in.Content,
		ToolCallsJSON: in.ToolCallsJSON, ToolCallID: in.ToolCallID, ToolName: in.ToolName,
		AttachmentsJSON: in.AttachmentsJSON, CreatedAt: now, DurationMs: in.DurationMs,
	}, nil
}

// ListMessages 会话内全部消息，时间正序（同毫秒按 id 字典序稳定）。会话
// 不存在或无消息都返回空切片——调用方持有会话 id 时无需再区分两种情况。
func (r *TaskRepo) ListMessages(sessionID string) ([]*AIMessage, error) {
	rows, err := r.db.Query(
		`SELECT id, session_id, role, content, tool_calls_json, tool_call_id, tool_name, attachments_json, created_at, duration_ms
		 FROM ai_messages WHERE session_id = ? ORDER BY created_at ASC, id ASC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("查询 AI 消息失败: %w", err)
	}
	defer rows.Close()
	var out []*AIMessage
	for rows.Next() {
		var m AIMessage
		var calls, callID, name, attachments sql.NullString
		var duration sql.NullInt64
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &calls, &callID, &name, &attachments, &m.CreatedAt, &duration); err != nil {
			return nil, fmt.Errorf("读取 AI 消息失败: %w", err)
		}
		m.ToolCallsJSON, m.ToolCallID, m.ToolName = calls.String, callID.String, name.String
		m.AttachmentsJSON = attachments.String
		if duration.Valid {
			m.DurationMs = &duration.Int64
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

// emptyToNil 空串转 nil（可空文本列统一存 NULL，避免空串/NULL 两种形态）。
func emptyToNil(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
