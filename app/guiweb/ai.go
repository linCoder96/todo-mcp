// GUI 内置 AI 的装配层（2026-12-10，M2 纯对话链路）：TaskService 暴露
// AI bindings，引擎在 goroutine 里流式生成并经 app.Event.Emit 推增量
//（ai:delta / ai:done / ai:error），前端 Events.On 渲染。工具调用（M3）
// 将在此文件扩展为多轮 agent 循环。
//
// 与 mobile.go 同一套模式：包级状态只在 Run() 装配后有意义，MCP 模式不进
// 本分支；emit 由 gui.Run 注入（events 包变量），测试里可直接替换。
package guiweb

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"todo-mcp/app/ai"
	"todo-mcp/app/store"
)

// aiDefaultPersona 未配置人设时的内置 system 提示（M4 会叠加任务上下文）。
const aiDefaultPersona = "你是桌面待办应用「待办」的内置 AI 助手。用简体中文交流，回复简洁、面向行动。"

// aiTestTimeout 测试连接的最长等待（非流式小请求，30 秒足够宽裕）。
const aiTestTimeout = 30 * time.Second

// aiEvents 是生成事件的出口（gui.Run 注入 app.Event.Emit 包装；nil 安全）。
var aiEvents func(event string, payload map[string]any)

// aiGen 是全局唯一的生成回合运行态：同一时刻只允许一个流式生成（本地单
// 用户应用的简化并发模型，避免同一会话事件交错）。
var aiGen struct {
	mu      sync.Mutex
	session string            // 正在生成的会话 id（空 = 空闲）
	cancel  context.CancelFunc // 非 nil 可取消当前生成
}

// aiProviderConfig store.AIConfig → ai.ProviderConfig（字段同口径直转）。
func aiProviderConfig(c *store.AIConfig) ai.ProviderConfig {
	return ai.ProviderConfig{
		Protocol:   c.Protocol,
		BaseURL:    c.BaseURL,
		APIKey:     c.APIKey,
		Model:      c.Model,
		ParamsJSON: c.ParamsJSON,
	}
}

// aiEmit nil 安全的事件出口。
func aiEmit(event string, payload map[string]any) {
	if aiEvents != nil {
		aiEvents(event, payload)
	}
}

// --- TaskService bindings（设置页 + 聊天面板）---

// AIConfig 读取模型接入配置（设置页回显；未配置返回 nil）。
func (s *TaskService) AIConfig() (*store.AIConfig, error) {
	return s.repo.LoadAIConfig()
}

// AISaveConfig 全量覆盖保存模型接入配置，返回保存后的值（含 UpdatedAt）。
func (s *TaskService) AISaveConfig(in store.AIConfig) (*store.AIConfig, error) {
	if err := s.repo.SaveAIConfig(&in); err != nil {
		return nil, err
	}
	return s.repo.LoadAIConfig()
}

// AITestConfig 用给定配置（可以是尚未保存的草稿）发一次最小请求验证连通，
// 返回模型回复文本；错误带出端点的可读信息（HTTP 状态/error.message）。
func (s *TaskService) AITestConfig(in store.AIConfig) (string, error) {
	provider, err := ai.NewProvider(aiProviderConfig(&in))
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), aiTestTimeout)
	defer cancel()
	msg, _, err := provider.StreamChat(ctx, ai.ChatRequest{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "请只回复四个字：连接成功"}},
	}, nil)
	if err != nil {
		return "", fmt.Errorf("测试连接失败: %w", err)
	}
	reply := strings.TrimSpace(msg.Content)
	if reply == "" {
		reply = "（模型返回空内容，但连接正常）"
	}
	return reply, nil
}

// AISessions 全部会话，最近活跃在前。
func (s *TaskService) AISessions() ([]*store.AISession, error) {
	return s.repo.ListSessions()
}

// AINewSession 新建会话（标题可空，默认「新会话」）。
func (s *TaskService) AINewSession(title string) (*store.AISession, error) {
	return s.repo.CreateSession(title)
}

// AIRenameSession 重命名会话。
func (s *TaskService) AIRenameSession(id, title string) error {
	return s.repo.RenameSession(id, title)
}

// AIDeleteSession 删除会话（级联删消息）；若正对该会话生成，先取消。
func (s *TaskService) AIDeleteSession(id string) error {
	aiCancelSession(id)
	return s.repo.DeleteSession(id)
}

// AIMessages 会话内全部消息（时间正序）。
func (s *TaskService) AIMessages(sessionID string) ([]*store.AIMessage, error) {
	return s.repo.ListMessages(sessionID)
}

// AISend 追加用户消息并立刻启动一次流式生成（异步：本方法返回即表示消息
// 已落库、生成已在后台开始，增量经 ai:delta 事件推送）。全局同时只允许
// 一个生成，冲突报错由前端提示。
func (s *TaskService) AISend(sessionID, text string) (*store.AIMessage, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("消息内容不能为空")
	}
	cfg, err := s.repo.LoadAIConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.Ready() {
		return nil, fmt.Errorf("尚未配置可用的 AI 模型，请先到设置页完成配置")
	}

	userMsg, err := s.repo.AppendMessage(sessionID, store.AIMessageInput{Role: store.AIRoleUser, Content: text})
	if err != nil {
		return nil, err
	}
	if err := aiBegin(sessionID, s.repo, cfg); err != nil {
		return nil, err
	}
	return userMsg, nil
}

// AICancel 取消当前生成（无生成时空操作）。
func (s *TaskService) AICancel() {
	aiCancelSession("")
}

// --- 引擎内部 ---

// aiBegin 记录并启动一次生成回合；已有生成时返回冲突错误。
func aiBegin(sessionID string, repo *store.TaskRepo, cfg *store.AIConfig) error {
	aiGen.mu.Lock()
	if aiGen.cancel != nil {
		aiGen.mu.Unlock()
		return fmt.Errorf("已有一次 AI 回复正在生成，请等待完成或先停止")
	}
	ctx, cancel := context.WithCancel(context.Background())
	aiGen.session, aiGen.cancel = sessionID, cancel
	aiGen.mu.Unlock()

	go func() {
		defer aiEnd()
		aiGenerate(ctx, repo, cfg, sessionID)
	}()
	return nil
}

// aiEnd 清空运行态（幂等）。
func aiEnd() {
	aiGen.mu.Lock()
	aiGen.session, aiGen.cancel = "", nil
	aiGen.mu.Unlock()
}

// aiCancelSession 取消当前生成；sessionID 非空时仅当生成属于该会话才取消
//（删会话场景），空串表示无条件取消（停止按钮）。
func aiCancelSession(sessionID string) {
	aiGen.mu.Lock()
	defer aiGen.mu.Unlock()
	if aiGen.cancel == nil {
		return
	}
	if sessionID != "" && aiGen.session != sessionID {
		return
	}
	aiGen.cancel()
	aiGen.cancel, aiGen.session = nil, ""
}

// aiGenerate 一次完整的生成回合：读历史 → 流式请求（增量逐条 ai:delta）→
// 落库 assistant 消息 → ai:done。取消/出错不落 assistant 消息（会话历史
// 保持成对的 user/assistant 轮次结构，下次发送重新完整回答）。
func aiGenerate(ctx context.Context, repo *store.TaskRepo, cfg *store.AIConfig, sessionID string) {
	provider, err := ai.NewProvider(aiProviderConfig(cfg))
	if err != nil {
		aiEmit("ai:error", map[string]any{"sessionId": sessionID, "error": err.Error()})
		return
	}
	history, err := repo.ListMessages(sessionID)
	if err != nil {
		aiEmit("ai:error", map[string]any{"sessionId": sessionID, "error": err.Error()})
		return
	}

	req := ai.ChatRequest{
		System:   aiSystemPrompt(cfg),
		Messages: aiConvertMessages(history),
	}
	msg, _, err := provider.StreamChat(ctx, req, func(d ai.StreamDelta) error {
		if d.Text == "" {
			return nil
		}
		aiEmit("ai:delta", map[string]any{"sessionId": sessionID, "text": d.Text})
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			log.Printf("AI 生成被取消 session=%s", sessionID)
			aiEmit("ai:done", map[string]any{"sessionId": sessionID, "cancelled": true})
			return
		}
		log.Printf("AI 生成失败 session=%s: %v", sessionID, err)
		aiEmit("ai:error", map[string]any{"sessionId": sessionID, "error": err.Error()})
		return
	}

	saved, err := repo.AppendMessage(sessionID, store.AIMessageInput{
		Role: store.AIRoleAssistant, Content: msg.Content,
	})
	if err != nil {
		aiEmit("ai:error", map[string]any{"sessionId": sessionID, "error": err.Error()})
		return
	}
	aiEmit("ai:done", map[string]any{"sessionId": sessionID, "message": saved})
}

// aiSystemPrompt 组装 system 提示：用户人设优先，空则内置默认（M4 在此
// 叠加任务上下文快照与工具清单）。
func aiSystemPrompt(cfg *store.AIConfig) string {
	if persona := strings.TrimSpace(cfg.Persona); persona != "" {
		return persona
	}
	return aiDefaultPersona
}

// aiConvertMessages 持久化历史 → 统一消息（M2 只回放 user/assistant 的
// 文本部分；tool 消息与工具调用数组的回放在 M3 agent 循环实现）。
func aiConvertMessages(history []*store.AIMessage) []ai.Message {
	out := make([]ai.Message, 0, len(history))
	for _, m := range history {
		switch m.Role {
		case store.AIRoleUser:
			out = append(out, ai.Message{Role: ai.RoleUser, Content: m.Content})
		case store.AIRoleAssistant:
			if m.Content != "" {
				out = append(out, ai.Message{Role: ai.RoleAssistant, Content: m.Content})
			}
		}
	}
	return out
}

// aiCancelAll 取消一切生成（Run 退出路径；先于 db.Close 执行）。
func aiCancelAll() {
	aiCancelSession("")
}
