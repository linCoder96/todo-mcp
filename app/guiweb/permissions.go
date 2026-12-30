// 工具权限闸门（2026-12-30 P1，圆桌会议裁定口径）：GUI 内置 AI 的每次工具
// 调用在 aiInvokeTool（ChatEngine 统一 tool-call 分发处）先过三态准入——
// allow 直接执行、confirm 弹窗等用户裁决、deny 直接禁止；裁决与执行结果都
// 落 ai_tool_audit（append-only）。
//
// 拦截点必须在统一分发处而非 mcp 包内：web_search / run_command 走 GUI 专属
// 注册路径，不在 mcp.BuildToolDefs 的 30 工具里，只挂 MCP dispatch 会漏掉
// 这两个最高风险工具（圆桌会议结论）。
package guiweb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"

	"todo-mcp/app/ai"
	"todo-mcp/app/mcp"
	"todo-mcp/app/store"
)

// aiToolCatalogEntry 设置页与闸门共用的工具目录条目。
type aiToolCatalogEntry struct {
	Name        string // 工具名
	Category    string // 设置页分组（docs/mcp.md §4 口径 + GUI 专属一类）
	Description string // 工具描述（BuildToolDefs / app/ai 声明同一来源）
	Default     string // 代码默认策略（覆盖行的对照基准）
}

// aiToolCategory 32 个工具的分类。
var aiToolCategory = map[string]string{
	"create_task": "任务", "list_tasks": "任务", "update_task": "任务",
	"start_task": "任务", "complete_task": "任务", "reopen_task": "任务",
	"archive_task": "任务", "unarchive_task": "任务", "remove_task": "任务",
	"create_field": "自定义字段", "list_fields": "自定义字段",
	"update_field": "自定义字段", "remove_field": "自定义字段",
	"attach_image": "附件", "remove_image": "附件", "attach_file": "附件",
	"attach_file_ref": "附件", "remove_file": "附件",
	"add_comment": "协作", "list_comments": "协作", "get_stats": "协作",
	"batch_create": "批量", "batch_update": "批量", "batch_complete": "批量",
	"create_note": "笔记", "list_notes": "笔记", "get_note": "笔记",
	"update_note": "笔记", "remove_note": "笔记", "search_notes": "笔记",
	ai.SearchToolName:   "GUI 专属",
	ai.CommandToolName:  "GUI 专属",
}

// aiToolDefaultPolicy 默认策略（圆桌会议主席裁定）：只读 allow、普通写
// confirm、删除/批量/run_command deny；web_search 只读 allow。与 MCP 工具
// 注解同源：readOnlyHint → allow，destructiveHint → deny，中性 → confirm。
var aiToolDefaultPolicy = map[string]string{
	"list_tasks": store.PolicyAllow, "list_comments": store.PolicyAllow,
	"list_fields": store.PolicyAllow, "get_stats": store.PolicyAllow,
	"list_notes": store.PolicyAllow, "get_note": store.PolicyAllow,
	"search_notes": store.PolicyAllow, ai.SearchToolName: store.PolicyAllow,
	"create_task": store.PolicyConfirm, "update_task": store.PolicyConfirm,
	"start_task": store.PolicyConfirm, "complete_task": store.PolicyConfirm,
	"reopen_task": store.PolicyConfirm, "archive_task": store.PolicyConfirm,
	"unarchive_task": store.PolicyConfirm, "create_field": store.PolicyConfirm,
	"update_field": store.PolicyConfirm, "attach_image": store.PolicyConfirm,
	"attach_file": store.PolicyConfirm, "attach_file_ref": store.PolicyConfirm,
	"add_comment": store.PolicyConfirm, "create_note": store.PolicyConfirm,
	"update_note": store.PolicyConfirm, "remove_note": store.PolicyConfirm,
	"remove_task": store.PolicyDeny, "remove_field": store.PolicyDeny,
	"remove_image": store.PolicyDeny, "remove_file": store.PolicyDeny,
	"batch_create": store.PolicyDeny, "batch_update": store.PolicyDeny,
	"batch_complete": store.PolicyDeny, ai.CommandToolName: store.PolicyDeny,
}

// aiToolNoRemember 「本会话记住」不可用的工具：物理删除、批量、本机命令——
// 即便被调成 confirm 也必须每次弹窗（圆桌会议：删除/批量/命令每次确认）。
var aiToolNoRemember = map[string]bool{
	"remove_task": true, "remove_field": true, "remove_image": true,
	"remove_file": true, "batch_create": true, "batch_update": true,
	"batch_complete": true, ai.CommandToolName: true,
}

// aiToolCatalog 汇出 32 个工具的目录：30 个 MCP 工具取 BuildToolDefs 的名称
// 与描述（同一份定义=目录与实际可调用集合零漂移），web_search / run_command
// 用 app/ai 的声明文案。
func aiToolCatalog(repo *store.TaskRepo) []aiToolCatalogEntry {
	entries := make([]aiToolCatalogEntry, 0, 32)
	for _, def := range mcp.BuildToolDefs(repo) {
		entries = append(entries, aiToolCatalogEntry{
			Name: def.Name, Category: aiToolCategory[def.Name],
			Description: def.Description, Default: aiToolDefaultPolicy[def.Name],
		})
	}
	entries = append(entries,
		aiToolCatalogEntry{Name: ai.SearchToolName, Category: "GUI 专属",
			Description: ai.SearchToolDesc, Default: aiToolDefaultPolicy[ai.SearchToolName]},
		aiToolCatalogEntry{Name: ai.CommandToolName, Category: "GUI 专属",
			Description: ai.CommandToolDesc, Default: aiToolDefaultPolicy[ai.CommandToolName]},
	)
	return entries
}

// aiKnownTool 报告工具是否在目录里（设置页保存前的白名单校验）。
func aiKnownTool(name string) bool {
	if _, ok := aiToolCategory[name]; ok {
		return true
	}
	_, ok := aiToolDefaultPolicy[name]
	return ok
}

// aiResolveToolPolicy 工具的生效策略：覆盖行 > 代码默认；目录外的未知工具
// 一律 deny（fail-closed）。读取失败降级为默认策略并记日志——权限判定不能
// 因读库异常放行，也不该让整个会话挂掉。
func aiResolveToolPolicy(repo *store.TaskRepo, tool string) string {
	if overrides, err := repo.ToolPermissionOverrides(); err == nil {
		if p, ok := overrides[tool]; ok {
			return p
		}
	} else {
		log.Printf("读取工具权限覆盖失败（降级用默认策略）: %v", err)
	}
	if d, ok := aiToolDefaultPolicy[tool]; ok {
		return d
	}
	return store.PolicyDeny
}

// aiConfirmTimeout confirm 等待用户弹窗应答的上限；超时自动拒绝（移动端
// 发起、桌面没人守着弹窗的统一安全语义）。var 便于测试缩短。
var aiConfirmTimeout = 120 * time.Second

// aiPermMemo 会话级「本会话记住」：sessionID → {tool + "\x00" + argsHash}。
// 同工具同参数在会话内自动放行，改参重批（圆桌会议验收口径）。仅内存，
// 进程退出即失效——「记住」本就是会话级临时提升，不落库不改持久三态。
var aiPermMemo = struct {
	sync.Mutex
	bySession map[string]map[string]bool
}{bySession: map[string]map[string]bool{}}

// aiPermPending 待确认请求：requestID → 应答 channel（AiPermissionRespond 回
// 填 approve / remember / reject）。生成是单 goroutine 串行等待，channel 带
// 1 缓冲：应答晚到（已超时清理）也不会阻塞响应方。
var aiPermPending = struct {
	sync.Mutex
	byID map[string]chan string
}{byID: map[string]chan string{}}

// aiPermRespond 按请求 id 回填一条裁决；请求不存在（已裁决/超时清理）报错，
// 由调用方给前端 toast。
func aiPermRespond(requestID, decision string) error {
	aiPermPending.Lock()
	ch, ok := aiPermPending.byID[requestID]
	aiPermPending.Unlock()
	if !ok {
		return fmt.Errorf("确认请求不存在或已超时")
	}
	ch <- decision
	return nil
}

// aiArgsHash 参数摘要：SHA-256 前 16 hex（审计与「本会话记住」共用同一份，
// 不存参数原文——参数可能含任务标题等用户内容）。
func aiArgsHash(args string) string {
	sum := sha256.Sum256([]byte(args))
	return hex.EncodeToString(sum[:])[:16]
}

// aiGateToolCall 一次工具调用的准入裁决。返回（命中策略, 决策, 是否放行,
// 拒绝回喂文本）：放行为 true 时回喂文本为空串，调用方继续执行；为 false
// 时回喂文本直接作为 tool 结果回喂模型（不中断回合，模型可告知用户）。
func aiGateToolCall(ctx context.Context, repo *store.TaskRepo, sessionID string, call ai.ToolCall) (string, string, bool, string) {
	policy := aiResolveToolPolicy(repo, call.Name)
	switch policy {
	case store.PolicyAllow:
		return policy, store.DecisionAllowed, true, ""
	case store.PolicyDeny:
		return policy, store.DecisionBlocked, false,
			fmt.Sprintf("工具调用被权限策略禁止: %s（可在设置页「工具权限」中调整）", call.Name)
	}

	// confirm：先看本会话记住（同工具同参数自动放行，改参重批）
	memoKey := call.Name + "\x00" + aiArgsHash(call.Arguments)
	aiPermMemo.Lock()
	remembered := aiPermMemo.bySession[sessionID][memoKey]
	aiPermMemo.Unlock()
	if remembered {
		return policy, store.DecisionRememberApproved, true, ""
	}

	requestID := uuid.NewString()
	ch := make(chan string, 1)
	aiPermPending.Lock()
	aiPermPending.byID[requestID] = ch
	aiPermPending.Unlock()
	defer func() {
		aiPermPending.Lock()
		delete(aiPermPending.byID, requestID)
		aiPermPending.Unlock()
	}()

	rememberable := !aiToolNoRemember[call.Name]
	aiEmit("ai:permission", map[string]any{
		"requestId": requestID, "sessionId": sessionID, "tool": call.Name,
		"args": call.Arguments, "rememberable": rememberable,
		"timeoutMs": aiConfirmTimeout.Milliseconds(),
	})
	select {
	case answer := <-ch:
		switch answer {
		case "approve":
			return policy, store.DecisionApproved, true, ""
		case "remember":
			if rememberable {
				aiPermMemo.Lock()
				if aiPermMemo.bySession[sessionID] == nil {
					aiPermMemo.bySession[sessionID] = map[string]bool{}
				}
				aiPermMemo.bySession[sessionID][memoKey] = true
				aiPermMemo.Unlock()
				return policy, store.DecisionRememberApproved, true, ""
			}
			// 前端对不可记住的工具不展示该选项；协议层兜底按单次批准
			return policy, store.DecisionApproved, true, ""
		default: // reject 与任何未知应答都按拒绝处理
			return policy, store.DecisionDenied, false,
				fmt.Sprintf("用户拒绝了本次工具调用: %s", call.Name)
		}
	case <-time.After(aiConfirmTimeout):
		return policy, store.DecisionAutoDenied, false,
			fmt.Sprintf("工具调用 %s 等待确认超时（%s），已自动拒绝", call.Name, aiConfirmTimeout)
	case <-ctx.Done():
		return policy, store.DecisionAutoDenied, false, "生成已取消，工具调用未执行"
	}
}

// ---------- 设置页 API 与弹窗应答 ----------

// ToolPermissionDTO 设置页 wire 形状：Policy 是生效策略（用户覆盖优先于默认）。
type ToolPermissionDTO struct {
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Policy      string `json:"policy"`     // 生效策略
	Default     string `json:"default"`    // 代码默认策略（前端据此标「默认」）
	Overridden  bool   `json:"overridden"` // 是否存在用户覆盖
}

// ToolPermissionCatalog 32 个工具的权限目录（设置页「工具权限」分区数据源）。
func (s *TaskService) ToolPermissionCatalog() ([]*ToolPermissionDTO, error) {
	overrides, err := s.repo.ToolPermissionOverrides()
	if err != nil {
		return nil, err
	}
	entries := aiToolCatalog(s.repo)
	out := make([]*ToolPermissionDTO, 0, len(entries))
	for _, e := range entries {
		policy, overridden := e.Default, false
		if p, ok := overrides[e.Name]; ok {
			policy, overridden = p, true
		}
		out = append(out, &ToolPermissionDTO{
			Name: e.Name, Category: e.Category, Description: e.Description,
			Policy: policy, Default: e.Default, Overridden: overridden,
		})
	}
	return out, nil
}

// SaveToolPermission 保存一个工具的策略覆盖（设置页三态切换）。
func (s *TaskService) SaveToolPermission(name, policy string) error {
	if !aiKnownTool(name) {
		return fmt.Errorf("未知工具: %s", name)
	}
	return s.repo.SaveToolPermission(name, policy)
}

// ResetToolPermission 清除一个工具的覆盖（回到代码默认策略；幂等）。
func (s *TaskService) ResetToolPermission(name string) error {
	if !aiKnownTool(name) {
		return fmt.Errorf("未知工具: %s", name)
	}
	return s.repo.ResetToolPermission(name)
}

// AiPermissionRespond 前端对 ai:permission 弹窗的应答。decision 取值
// approve（本次批准）/ remember（批准并本会话记住）/ reject（拒绝）。
// 请求不存在或已超时清理时报错，由前端 toast 提示。
func (s *TaskService) AiPermissionRespond(requestID, decision string) error {
	switch decision {
	case "approve", "remember", "reject":
	default:
		return fmt.Errorf("非法应答: %s", decision)
	}
	return aiPermRespond(requestID, decision)
}
