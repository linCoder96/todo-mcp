// GUI 内置 AI 的工具权限存取与调用审计（2026-12-30，v23 迁移）。
//
// tool_permissions 只存用户对默认策略的覆盖（按工具名一行）；无覆盖行的工具
// 用 guiweb 工具注册表里的代码默认策略，表清空 = 全部回默认。审计表
// append-only：每次工具调用一条（含被拒绝/禁止的），只追加不更新。
// 写入方只有 guiweb 引擎；MCP 模式不启动 AI，不碰这两张表。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// 权限策略三态（tool_permissions.policy / ai_tool_audit.policy 取值）。
const (
	PolicyAllow   = "allow"   // 无条件允许
	PolicyConfirm = "confirm" // 调用前需 GUI 弹窗确认
	PolicyDeny    = "deny"    // 一律禁止
)

// 审计入口（ai_tool_audit.source）。
const (
	AuditSourceGui    = "gui"    // 桌面聊天面板
	AuditSourceMobile = "mobile" // 移动端聊天
)

// 准入决策（ai_tool_audit.decision）。
const (
	DecisionAllowed          = "allowed"          // 策略 allow，直接放行
	DecisionApproved         = "approved"         // 策略 confirm，用户弹窗批准
	DecisionRememberApproved = "remember_approved" // 策略 confirm，命中本会话记住自动放行
	DecisionDenied           = "denied"           // 策略 confirm，用户弹窗拒绝
	DecisionAutoDenied       = "auto_denied"      // 策略 confirm，等待超时/生成被取消自动拒绝
	DecisionBlocked          = "blocked"          // 策略 deny，直接禁止
)

// validPolicies / validDecisions / validSources 是落库前的枚举白名单
// （CHECK 约束兜底，应用层先拒给友好错误）。
var validPolicies = map[string]bool{PolicyAllow: true, PolicyConfirm: true, PolicyDeny: true}

var validDecisions = map[string]bool{
	DecisionAllowed: true, DecisionApproved: true, DecisionRememberApproved: true,
	DecisionDenied: true, DecisionAutoDenied: true, DecisionBlocked: true,
}

var validSources = map[string]bool{AuditSourceGui: true, AuditSourceMobile: true}

// ToolAuditEntry AppendToolAudit 的入参（ID/时间戳由 DAO 生成）。
type ToolAuditEntry struct {
	SessionID string // AI 会话 id
	Tool      string // 工具名
	Source    string // 入口（AuditSourceGui / AuditSourceMobile）
	Policy    string // 命中策略
	Decision  string // 准入决策
	OK        *bool  // 执行结果；nil = 未执行（拒绝/禁止/取消）
	ArgsHash  string // 参数 SHA-256 前 16 hex（脱敏，不存原文）
}

// ToolAudit 是一条工具调用审计记录（ListToolAudit 出参）。
type ToolAudit struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Tool      string `json:"tool"`
	Source    string `json:"source"`
	Policy    string `json:"policy"`
	Decision  string `json:"decision"`
	OK        *bool  `json:"ok"`
	ArgsHash  string `json:"argsHash"`
	CreatedAt int64  `json:"createdAt"`
}

// ToolPermissionOverrides 读全部覆盖行：工具名 → 策略。空 map = 无覆盖。
func (r *TaskRepo) ToolPermissionOverrides() (map[string]string, error) {
	rows, err := r.db.QueryContext(context.Background(),
		`SELECT tool_name, policy FROM tool_permissions`)
	if err != nil {
		return nil, fmt.Errorf("读取工具权限覆盖失败: %w", err)
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var name, policy string
		if err := rows.Scan(&name, &policy); err != nil {
			return nil, fmt.Errorf("读取工具权限覆盖失败: %w", err)
		}
		out[name] = policy
	}
	return out, rows.Err()
}

// SaveToolPermission 覆盖一个工具的策略（UPSERT）。策略枚举在应用层先校验。
func (r *TaskRepo) SaveToolPermission(tool, policy string) error {
	if !validPolicies[policy] {
		return fmt.Errorf("非法权限策略 %q（应为 allow/confirm/deny）", policy)
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO tool_permissions (tool_name, policy, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(tool_name) DO UPDATE SET policy = excluded.policy, updated_at = excluded.updated_at`,
		tool, policy, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("保存工具权限失败: %w", err)
	}
	return nil
}

// ResetToolPermission 删除一个工具的覆盖行（该工具回到代码默认策略）。
// 幂等：无覆盖行时静默成功——「回到默认」重复点无副作用。
func (r *TaskRepo) ResetToolPermission(tool string) error {
	_, err := r.db.ExecContext(context.Background(),
		`DELETE FROM tool_permissions WHERE tool_name = ?`, tool)
	if err != nil {
		return fmt.Errorf("重置工具权限失败: %w", err)
	}
	return nil
}

// AppendToolAudit 追加一条工具调用审计（append-only，无更新/删除语义）。
// 返回落库后的完整记录（含生成的 id 与时间戳）。
func (r *TaskRepo) AppendToolAudit(e ToolAuditEntry) (*ToolAudit, error) {
	switch {
	case e.SessionID == "":
		return nil, errors.New("审计记录缺少会话 id")
	case e.Tool == "":
		return nil, errors.New("审计记录缺少工具名")
	case !validSources[e.Source]:
		return nil, fmt.Errorf("非法审计入口 %q", e.Source)
	case !validPolicies[e.Policy]:
		return nil, fmt.Errorf("非法审计策略 %q", e.Policy)
	case !validDecisions[e.Decision]:
		return nil, fmt.Errorf("非法审计决策 %q", e.Decision)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("生成 UUIDv7 失败: %w", err)
	}
	now := time.Now().UnixMilli()
	var okVal any
	if e.OK != nil {
		if *e.OK {
			okVal = 1
		} else {
			okVal = 0
		}
	}
	_, err = r.db.ExecContext(context.Background(),
		`INSERT INTO ai_tool_audit (id, session_id, tool, source, policy, decision, ok, args_hash, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id.String(), e.SessionID, e.Tool, e.Source, e.Policy, e.Decision, okVal, e.ArgsHash, now)
	if err != nil {
		return nil, fmt.Errorf("写入工具审计失败: %w", err)
	}
	return &ToolAudit{
		ID: id.String(), SessionID: e.SessionID, Tool: e.Tool, Source: e.Source,
		Policy: e.Policy, Decision: e.Decision, OK: e.OK, ArgsHash: e.ArgsHash, CreatedAt: now,
	}, nil
}

// ListToolAudit 最近 limit 条审计（created_at 倒序；limit ≤ 0 视为 100）。
func (r *TaskRepo) ListToolAudit(limit int) ([]*ToolAudit, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.QueryContext(context.Background(),
		`SELECT id, session_id, tool, source, policy, decision, ok, args_hash, created_at
		 FROM ai_tool_audit ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("读取工具审计失败: %w", err)
	}
	defer rows.Close()
	var out []*ToolAudit
	for rows.Next() {
		var a ToolAudit
		var okVal sql.NullInt64
		if err := rows.Scan(&a.ID, &a.SessionID, &a.Tool, &a.Source, &a.Policy,
			&a.Decision, &okVal, &a.ArgsHash, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("读取工具审计失败: %w", err)
		}
		if okVal.Valid {
			ok := okVal.Int64 == 1
			a.OK = &ok
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}
