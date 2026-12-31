// GUI 内置 AI 的装配层（2026-12-10，M2 对话链路 + M3 agent 工具循环）：
// TaskService 暴露 AI bindings，引擎在 goroutine 里跑多轮 function calling
// （进程内直调 mcp.BuildToolDefs 的同一份 30 工具定义 = 「MCP 自洽」），
// 增量与工具事件经 app.Event.Emit 推送（ai:delta / ai:tool / ai:done /
// ai:error），前端 Events.On 渲染。
//
// 与 mobile.go 同一套模式：包级状态只在 Run() 装配后有意义，MCP 模式不进
// 本分支；emit 由 gui.Run 注入（events 包变量），测试里可直接替换。
package guiweb

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"todo-mcp/app/ai"
	"todo-mcp/app/mcp"
	"todo-mcp/app/mobile"
	"todo-mcp/app/store"
)

// aiDefaultPersona 未配置人设时的内置 system 提示（M4 会叠加任务上下文）。
const aiDefaultPersona = "你是桌面待办应用「待办」的内置 AI 助手。用简体中文交流，回复简洁、面向行动。"

// aiTestTimeout 测试连接的最长等待（非流式小请求，30 秒足够宽裕）。
const aiTestTimeout = 30 * time.Second

// aiToolResultMax 工具结果回喂/落库前的截断上限（字符）。list_tasks 全量
// JSON 可能很大，超出截断并标注——模型拿摘要足够决策，上下文也不爆。
const aiToolResultMax = 16000

// aiToolDirective 注入 system 的工具使用说明（M3 agent 循环的台词）。
const aiToolDirective = "\n\n你可以调用提供的工具直接读写待办数据（查询/新建/更新/完成/动态/统计等）。需要数据时先查再答，不要凭空编造任务状态；工具会返回 JSON 结果，多步调用直到能给出最终回答；回答用简体中文、简洁、面向行动。"

// aiNoteRefDirective 注入 system 的笔记引用语法（2026-12-22）：用户在消息里
// 贴入「@笔记:folder/name.md」时，先按路径拆出 folder 与 name 调 get_note 读全文再答。
const aiNoteRefDirective = "\n\n用户消息里的「@笔记:相对路径」（如 @笔记:工作/方案.md，根目录为 @笔记:方案.md）是对本地 Markdown 笔记的引用：回答前先用 get_note 工具读取该笔记（folder 取路径中除最后一段外的部分，name 取最后一段去掉 .md），基于笔记正文回答并注明引用了哪篇笔记，不要凭空猜测内容；引用多篇就分别读取。"

// aiTaskRefDirective 注入 system 的任务引用语法（2026-12-23）：用户在消息里
// 贴入「@任务:标题」时，先用 list_tasks 按标题定位该任务再答。
const aiTaskRefDirective = "\n\n用户消息里的「@任务:标题」（如 @任务:交周报）是对本地待办任务的引用：回答前先用 list_tasks 工具定位该任务（filter 传 [{field:\"title\",op:\"contains\",value:\"标题\"}]，多条同名时挑状态最相关的一条并说明），需要动态时再用 list_comments（task_id 传该任务 id），基于真实数据回答并注明引用了哪条任务，不要凭空猜测内容。"

// aiContextMaxMessages 回放历史的条数预算（超出从最旧开始丢，见 aiTrimMessages）。
const aiContextMaxMessages = 60

// 会话运行态（2026-12-16 多会话并发）：working=生成中，done=本回合完成，
// error=本回合失败，idle=空闲/已取消（前端无状态即 idle）。
const (
	aiStatusWorking = "working"
	aiStatusDone    = "done"
	aiStatusError   = "error"
	aiStatusIdle    = "idle"
)

// aiEvents 是生成事件的出口（gui.Run 注入 app.Event.Emit 包装；nil 安全）。
var aiEvents func(event string, payload map[string]any)

// aiRunning 按会话记录正在进行的生成：每个会话独立一把 cancel，互不阻塞。
// 单会话内仍只允许一个回合（避免同会话事件/落库交错）；空 sessionID 的
// 取消表示「全部」（停止全部 / 退出路径），指定 id 只取消那一个会话。
// map 里放指针而非 cancel 函数值：函数值不可比较，结束时要确认登记的还是
// 自己，避免旧回合误删新回合的运行态。
type aiGeneration struct {
	sessionID string
	cancel    context.CancelFunc
}

var aiRunning = struct {
	mu        sync.Mutex
	bySession map[string]*aiGeneration
}{bySession: make(map[string]*aiGeneration)}

// aiEmitStatus 会话状态变更事件（前端据此在会话列表显示 working/done/
// error/idle；与 ai:done/ai:error 同一出口，面板关闭时也能收到）。
func aiEmitStatus(sessionID, status string) {
	aiEmit("ai:status", map[string]any{"sessionId": sessionID, "status": status})
}

// aiProviderConfig store.AIConfig → ai.ProviderConfig（统一走 app/ai 的转换，
// 移动端语音提取端点复用同一实现）。
func aiProviderConfig(c *store.AIConfig) ai.ProviderConfig {
	return ai.ConfigFromStore(c)
}

// aiEmit nil 安全的事件出口：桌面窗口走 aiEvents，移动端 SSE 订阅者走
// aiBroadcast（同一份事件两路投递，互不影响）。
func aiEmit(event string, payload map[string]any) {
	if aiEvents != nil {
		aiEvents(event, payload)
	}
	aiBroadcast(event, payload)
}

// aiSubscriberBuffer 单个移动端订阅者的事件缓冲。生成事件频率低、帧小，
// 256 足够吸收瞬时积压；超出即丢弃该帧而非阻塞生成——终态可由移动端
// messages 端点补全，丢增量只影响打字效果，不影响消息完整性。
const aiSubscriberBuffer = 256

// aiSubscribers 移动端 SSE 订阅者（2026-12-29 移动端聊天）：事件多播注册表。
// 发送与取消订阅都在 mu 内完成——aiBroadcast 不会向已关闭的 channel 发送。
var aiSubscribers = struct {
	mu   sync.Mutex
	next int
	subs map[int]chan mobile.ChatEvent
}{subs: make(map[int]chan mobile.ChatEvent)}

// aiSubscribe 订阅生成事件流，返回事件 channel 与取消订阅函数（幂等）。
func aiSubscribe() (<-chan mobile.ChatEvent, func()) {
	ch := make(chan mobile.ChatEvent, aiSubscriberBuffer)
	aiSubscribers.mu.Lock()
	id := aiSubscribers.next
	aiSubscribers.next++
	aiSubscribers.subs[id] = ch
	aiSubscribers.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			aiSubscribers.mu.Lock()
			defer aiSubscribers.mu.Unlock()
			if _, ok := aiSubscribers.subs[id]; ok {
				delete(aiSubscribers.subs, id)
				close(ch)
			}
		})
	}
}

// aiBroadcast 把事件发给全部移动端订阅者。终态帧（ai:done/ai:error）不丢：
// 缓冲满时阻塞发送（订阅者通常即时排空，持锁时间短），保证 SSE 循环必能
// 收口、移动端不会永久挂起；非终态帧（增量/工具中间态）可丢，只影响打字
// 效果与工具卡片，不影响最终一致性（落库消息由 messages 端点补全）。
func aiBroadcast(event string, payload map[string]any) {
	aiSubscribers.mu.Lock()
	defer aiSubscribers.mu.Unlock()
	terminal := event == "ai:done" || event == "ai:error"
	for _, ch := range aiSubscribers.subs {
		ev := mobile.ChatEvent{Name: event, Payload: payload}
		if terminal {
			// 终态帧必须送达：阻塞到订阅者排空（SSE 循环读走即返回）。
			ch <- ev
			continue
		}
		select {
		case ch <- ev:
		default:
		}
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
// 已落库、生成已在后台开始，增量经 ai:delta 事件推送）。attachments 为
// 随消息上传的附件元数据（2026-12-15 聊天附件；nil/空 = 纯文本消息）。
// 文本与附件都为空时报错；同一会话同时只允许一个生成（其他会话可并发），
// 冲突报错由前端提示。
func (s *TaskService) AISend(sessionID, text string, attachments []store.ChatAttachment) (*store.AIMessage, error) {
	return s.aiSend(sessionID, text, attachments, store.AuditSourceGui)
}

// aiSend AISend 的内部分派：source 记入工具审计入口（桌面聊天面板与移动端
// 聊天共用同一引擎，仅在审计口径上区分来源；移动端经 mobileChatEngine 进入）。
func (s *TaskService) aiSend(sessionID, text string, attachments []store.ChatAttachment, source string) (*store.AIMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" && len(attachments) == 0 {
		return nil, fmt.Errorf("消息内容不能为空")
	}
	if len(attachments) > store.MaxChatAttachmentsPerMsg {
		return nil, fmt.Errorf("每条消息最多 %d 个附件", store.MaxChatAttachmentsPerMsg)
	}
	seen := make(map[string]bool, len(attachments))
	for _, att := range attachments {
		if att.StoredName == "" || seen[att.StoredName] {
			return nil, fmt.Errorf("附件 %q 缺少存储名或重复", att.FileName)
		}
		seen[att.StoredName] = true
		path, err := s.repo.ChatAttachmentPath(sessionID, att.StoredName)
		if err != nil {
			return nil, fmt.Errorf("附件 %q 不可用: %w", att.FileName, err)
		}
		if _, err := os.Stat(path); err != nil {
			return nil, fmt.Errorf("附件 %q 的文件不存在，请重新上传", att.FileName)
		}
	}
	cfg, err := s.repo.LoadAIConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.Ready() {
		return nil, fmt.Errorf("尚未配置可用的 AI 模型，请先到设置页完成配置")
	}

	attachmentsJSON := store.MarshalChatAttachments(attachments)
	var userMsg *store.AIMessage
	// 先占会话槽位、再落 user 消息：同会话并发时在 aiBegin 内就被拒绝，
	// 不会留下「发了却没生成」的孤立用户消息（多会话并发前的旧口径）。
	err = aiBegin(sessionID, s.repo, cfg, s.changed, s.skillsDir, source, func() error {
		msg, err := s.repo.AppendMessage(sessionID, store.AIMessageInput{
			Role: store.AIRoleUser, Content: text, AttachmentsJSON: attachmentsJSON,
		})
		if err == nil {
			userMsg = msg
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return userMsg, nil
}

// AIPutChatAttachment 把内存字节存为聊天附件（粘贴 / 浏览器 File 走这里）。
func (s *TaskService) AIPutChatAttachment(sessionID, name string, data []byte) (*store.ChatAttachment, error) {
	return s.repo.AddChatAttachmentBytes(sessionID, name, data)
}

// AIPutChatAttachmentFromPath 从磁盘路径存为聊天附件（系统文件选择器 /
// 原生拖放走这里：WebView 里拿不到 File 内容，只能按路径交给 Go 读）。
func (s *TaskService) AIPutChatAttachmentFromPath(sessionID, path string) (*store.ChatAttachment, error) {
	return s.repo.AddChatAttachmentFromPath(sessionID, path)
}

// AICancel 取消所有正在进行的生成（无生成时空操作）。
func (s *TaskService) AICancel() {
	aiCancelSession("")
}

// AICancelSession 只取消指定会话的生成（聊天面板「停止生成」按会话粒度；
// 其他会话继续跑）。无该会话生成时空操作。
func (s *TaskService) AICancelSession(sessionID string) {
	aiCancelSession(sessionID)
}

// --- 引擎内部 ---

// aiBegin 登记并启动一次生成回合；同会话已有回合时返回冲突错误，不同
// 会话互不干扰（2026-12-16 多会话并发）。
func aiBegin(sessionID string, repo *store.TaskRepo, cfg *store.AIConfig, afterTool func(), skillsDir, source string, beforeStart func() error) error {
	aiRunning.mu.Lock()
	if aiRunning.bySession[sessionID] != nil {
		aiRunning.mu.Unlock()
		return fmt.Errorf("该会话已有一次 AI 回复正在生成，请等待完成或先停止")
	}
	ctx, cancel := context.WithCancel(context.Background())
	gen := &aiGeneration{sessionID: sessionID, cancel: cancel}
	aiRunning.bySession[sessionID] = gen
	aiRunning.mu.Unlock()
	// 槽位已占，落库发生在 goroutine 启动前：生成回合读历史必定看到这条
	// user 消息；落库失败则释放槽位，不让会话卡住。
	if beforeStart != nil {
		if err := beforeStart(); err != nil {
			aiEnd(gen)
			return err
		}
	}

	go func() {
		defer aiEnd(gen)
		aiEmitStatus(sessionID, aiStatusWorking)
		aiGenerate(ctx, repo, cfg, sessionID, afterTool, skillsDir, source)
	}()
	return nil
}

// aiEnd 清掉自己那次登记（幂等；只删仍属于自己的条目）。
func aiEnd(gen *aiGeneration) {
	aiRunning.mu.Lock()
	if aiRunning.bySession[gen.sessionID] == gen {
		delete(aiRunning.bySession, gen.sessionID)
	}
	aiRunning.mu.Unlock()
}

// aiCancelSession 取消生成：sessionID 为空 = 取消全部；非空 = 只取消该
// 会话。取消后不立即删登记——回合会看到 ctx.Err 并发 ai:done(cancelled)，
// 由 aiEnd 收尾；期间同会话再发消息仍报冲突，避免事件交错。
func aiCancelSession(sessionID string) {
	aiRunning.mu.Lock()
	var targets []*aiGeneration
	if sessionID == "" {
		for _, gen := range aiRunning.bySession {
			targets = append(targets, gen)
		}
	} else if gen := aiRunning.bySession[sessionID]; gen != nil {
		targets = append(targets, gen)
	}
	aiRunning.mu.Unlock()
	for _, gen := range targets {
		gen.cancel()
	}
}

// aiGenerate 一次完整的 agent 回合（M3 function calling 循环）：
//
//	读历史 → [流式请求 → 落库 assistant（含工具调用数组）→ 无调用则结束；
//	有调用则逐个执行（ai:tool 事件 + 结果落库 + 广播 tasks:changed）→ 回喂
//	模型进入下一轮]× 无上限（2026-12-14 用户拍板去掉轮数限制，靠手动停止：
//	停止按钮 → ctx 取消 → 连带杀请求/子进程）。
//
// 每轮的 assistant / tool 消息即时落库：中途取消或出错，已发生的工具调用
// 与结果都保留在会话里（可追溯）；下一轮发送时作为历史完整回放。
func aiGenerate(ctx context.Context, repo *store.TaskRepo, cfg *store.AIConfig, sessionID string, afterTool func(), skillsDir, source string) (status string) {
	// 终态由这里统一广播：默认 error；正常完成 = done；所有失败出口
	// 都经 aiGenerateFail（内部按 ctx 判定取消 = idle，避免删会话后落库
	// 失败误报 ai:error）。终态在此前已确定，不再按 defer 时的 ctx 改写，
	// 防止把刚发出的 error 覆盖成 idle 导致重试入口消失。
	status = aiStatusError
	defer func() { aiEmitStatus(sessionID, status) }()
	provider, err := ai.NewProvider(aiProviderConfig(cfg))
	if err != nil {
		status = aiGenerateFail(ctx, sessionID, err)
		return
	}
	// MCP 自洽：与 stdio server 消费同一份 30 工具定义（BuildToolDefs），
	// schema/校验/语义零偏差。每个生成回合重建一次（绑定当前 repo）。
	toolDefs := mcp.BuildToolDefs(repo)
	tools := make([]ai.Tool, 0, len(toolDefs))
	for _, def := range toolDefs {
		tools = append(tools, ai.Tool{Name: def.Name, Description: def.Description, InputSchema: json.RawMessage(def.InputSchema)})
	}

	history, err := repo.ListMessages(sessionID)
	if err != nil {
		status = aiGenerateFail(ctx, sessionID, err)
		return
	}
	// 联网搜索（2026-12-12）：配置了搜索源就叠加 web_search 工具与使用说明
	// （GUI 专属能力，不进 MCP 的 30 工具口径）；构造失败降级为不暴露，
	// 不阻断对话。
	searcher := aiNewSearcher(cfg)
	if searcher != nil {
		tools = append(tools, ai.Tool{Name: ai.SearchToolName, Description: ai.SearchToolDesc, InputSchema: json.RawMessage(ai.SearchToolSchema)})
	}
	// 本机命令（2026-12-14，用户拍板不做白名单）：开关开启即叠加 run_command
	// （GUI 专属，不进 MCP 口径；工程底线=超时杀死+输出截断，见 app/ai/command.go）。
	if cfg.RunCommandEnabled {
		tools = append(tools, ai.Tool{Name: ai.CommandToolName, Description: ai.CommandToolDesc, InputSchema: json.RawMessage(ai.CommandToolSchema)})
	}
	system := aiSystemPrompt(cfg) + aiToolDirective + aiNoteRefDirective + aiTaskRefDirective + aiSearchSystemPart(searcher) + aiCommandSystemPart(cfg) + aiSkillsSystemPart(skillsDir)
	if snap := aiContextSnapshot(repo); snap != "" {
		system += "\n\n" + snap
	}
	messages := aiTrimMessages(aiConvertMessages(repo, history))

	for {
		req := ai.ChatRequest{System: system, Messages: messages, Tools: tools}
		stepStart := time.Now()
		msg, _, err := provider.StreamChat(ctx, req, func(d ai.StreamDelta) error {
			if d.Reasoning != "" {
				// 推理模型的思考流：只推前端展示（暗色块），不落库
				aiEmit("ai:reasoning", map[string]any{"sessionId": sessionID, "text": d.Reasoning})
			}
			if d.Text == "" {
				return nil
			}
			aiEmit("ai:delta", map[string]any{"sessionId": sessionID, "text": d.Text})
			return nil
		})
		if err != nil {
			status = aiGenerateFail(ctx, sessionID, err)
			return
		}
		// 本轮生成耗时（本机与模型端点之间一次完整请求-流式往返）
		stepMs := time.Since(stepStart).Milliseconds()

		// assistant 消息（文本 + 工具调用数组）先落库再决定走向；耗时记在
		// 这条消息上（每轮口径，2026-12-11-chat-timing）。
		callsJSON := marshalToolCalls(msg.ToolCalls)
		saved, err := repo.AppendMessage(sessionID, store.AIMessageInput{
			Role: store.AIRoleAssistant, Content: msg.Content, ToolCallsJSON: callsJSON,
			DurationMs: &stepMs,
		})
		if err != nil {
			status = aiGenerateFail(ctx, sessionID, err)
			return
		}
		messages = append(messages, msg)

		if len(msg.ToolCalls) == 0 {
			status = aiStatusDone
			aiEmit("ai:done", map[string]any{"sessionId": sessionID, "message": saved})
			return
		}

		// 逐个执行工具调用：结果作为 tool 消息落库并回喂（失败也回喂，
		// 模型可自行修正参数重试，不中断回合）。工具耗时记在 tool 消息上。
		for _, call := range msg.ToolCalls {
			resultText, elapsedMs, _ := aiInvokeTool(ctx, repo, toolDefs, call, sessionID, source, afterTool, searcher, cfg.RunCommandEnabled)
			if _, err := repo.AppendMessage(sessionID, store.AIMessageInput{
				Role: store.AIRoleTool, Content: resultText,
				ToolCallID: call.ID, ToolName: call.Name,
				DurationMs: &elapsedMs,
			}); err != nil {
				status = aiGenerateFail(ctx, sessionID, err)
				return
			}
			messages = append(messages, ai.Message{
				Role: ai.RoleTool, Content: resultText,
				ToolCallID: call.ID, ToolName: call.Name,
			})
		}
	}
}

// aiGenerateFail 统一的回合失败出口：取消 → ai:done(cancelled)+idle；其余
// → ai:error+error。返回终态供 aiGenerate 的 status 广播使用。
func aiGenerateFail(ctx context.Context, sessionID string, err error) string {
	if ctx.Err() != nil {
		log.Printf("AI 生成被取消 session=%s", sessionID)
		aiEmit("ai:done", map[string]any{"sessionId": sessionID, "cancelled": true})
		return aiStatusIdle
	}
	log.Printf("AI 生成失败 session=%s: %v", sessionID, err)
	aiEmit("ai:error", map[string]any{"sessionId": sessionID, "error": err.Error()})
	return aiStatusError
}

// aiInvokeTool 闸门 + 执行一次工具调用：ai:permission 三态准入（allow 直通 /
// confirm 弹窗等裁决 / deny 禁止，见 permissions.go）→ 放行才进程内直调 →
// 结果截断 → ai:tool end 事件 → 广播 tasks:changed（模型改了任务，列表要
// 联动）。返回（回喂文本, 执行毫秒, 是否成功）。参数错误与业务失败都以失败
// 文本回喂，模型可据此修正重试——不中断回合。被拒/禁止/超时的调用同样
// 发 ai:tool end（ok=false），前端卡片正常闭合。耗时同时落库到 tool 消息。
// 每次调用（含未放行的）都追加一条 ai_tool_audit；写失败只记日志，不影响
// 执行链路。web_search / run_command 是 GUI 专属叠加工具：走各自后端而非
// 任务工具，只读外部信息/执行命令、不碰任务库，不广播 tasks:changed。
func aiInvokeTool(ctx context.Context, repo *store.TaskRepo, defs []*mcp.ToolDef, call ai.ToolCall, sessionID, source string, afterTool func(), searcher ai.SearchProvider, runCommand bool) (string, int64, bool) {
	start := time.Now()
	aiEmit("ai:tool", map[string]any{
		"sessionId": sessionID, "callId": call.ID, "name": call.Name,
		"args": call.Arguments, "phase": "start",
	})
	policy, decision, proceed, denyText := aiGateToolCall(ctx, repo, sessionID, call, runCommand)
	var text string
	ok := false
	if proceed {
		text, ok = aiExecuteTool(ctx, defs, call, searcher, runCommand)
	} else {
		text = denyText
	}
	elapsed := time.Since(start).Milliseconds()

	// 审计（append-only）：放行的记执行结果，未放行的 ok=NULL（未执行）
	var okPtr *bool
	if proceed {
		okPtr = &ok
	}
	if _, err := repo.AppendToolAudit(store.ToolAuditEntry{
		SessionID: sessionID, Tool: call.Name, Source: source, Policy: policy,
		Decision: decision, OK: okPtr, ArgsHash: aiArgsHash(call.Arguments),
	}); err != nil {
		log.Printf("工具审计写入失败 tool=%s decision=%s: %v", call.Name, decision, err)
	}

	aiEmit("ai:tool", map[string]any{
		"sessionId": sessionID, "callId": call.ID, "name": call.Name,
		"phase": "end", "ok": ok, "result": truncateToolResult(text, 300), "elapsedMs": elapsed,
	})
	if proceed && call.Name != ai.SearchToolName && call.Name != ai.CommandToolName && afterTool != nil {
		afterTool() // 与 TaskService 写路径同源：前端列表按 tasks:changed 刷新
	}
	return text, elapsed, ok
}

// aiExecuteTool 闸门放行后的实际执行：web_search / run_command 走各自后端，
// 其余 30 个任务工具进程内直调 mcp.InvokeTool（MCP 自洽）。
func aiExecuteTool(ctx context.Context, defs []*mcp.ToolDef, call ai.ToolCall, searcher ai.SearchProvider, runCommand bool) (string, bool) {
	switch {
	case call.Name == ai.SearchToolName && searcher != nil:
		return aiRunSearch(ctx, searcher, call)
	case call.Name == ai.CommandToolName && runCommand:
		return aiRunCommandTool(ctx, call)
	default:
		out, err := mcp.InvokeTool(ctx, defs, call.Name, json.RawMessage(call.Arguments))
		if err != nil {
			return fmt.Sprintf("工具执行失败: %v", err), false
		}
		return truncateToolResult(string(out), aiToolResultMax), true
	}
}

// aiNewSearcher 按配置构造联网搜索后端（var 便于测试替换为桩）：未配置返回
// nil；配置异常（tavily 缺 key / 未知源）降级为 nil 并记日志——搜索是增强
// 能力，不阻断对话。
var aiNewSearcher = func(cfg *store.AIConfig) ai.SearchProvider {
	sp, err := ai.NewSearchProvider(cfg.SearchProvider, cfg.SearchAPIKey)
	if err != nil {
		log.Printf("联网搜索不可用（provider=%q）: %v", cfg.SearchProvider, err)
		return nil
	}
	return sp
}

// aiSearchSystemPart 搜索可用时给 system 追加使用说明，未启用返回空串。
func aiSearchSystemPart(searcher ai.SearchProvider) string {
	if searcher == nil {
		return ""
	}
	return ai.SearchDirective
}

// aiCommandSystemPart 命令工具开启时给 system 追加使用说明。
func aiCommandSystemPart(cfg *store.AIConfig) string {
	if cfg == nil || !cfg.RunCommandEnabled {
		return ""
	}
	return ai.CommandDirective
}

// aiRunCommandTool 执行一次 run_command：解析参数 → 跑命令 → 结果文本化
// 回喂。命令本体写进回喂文本（tool 卡片展开可见、落库可追溯）；超时与
// 非零退出码都按正常结果回喂（模型要看输出自行诊断），只有启动失败才按
// 「工具执行失败」回喂。
func aiRunCommandTool(ctx context.Context, call ai.ToolCall) (string, bool) {
	var args struct {
		Command   string `json:"command"`
		TimeoutMs int    `json:"timeout_ms"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return "工具执行失败: run_command 需要字符串参数 command（命令行），timeout_ms 可选（1000-300000）", false
	}
	res, err := ai.RunCommand(ctx, args.Command, ai.ClampCommandTimeout(args.TimeoutMs))
	if err != nil {
		return fmt.Sprintf("工具执行失败: %v", err), false
	}
	status := fmt.Sprintf("退出码 %d", res.ExitCode)
	if res.Timeout {
		status = "超时强制终止"
	}
	output := res.Output
	if strings.TrimSpace(output) == "" {
		output = "（空）"
	}
	out := fmt.Sprintf("命令: %s\n%s\n输出:\n%s", args.Command, status, output)
	return truncateToolResult(out, aiToolResultMax), true
}

// aiSkillsSystemPart 读技能目录拼 system 片段（每回合现读，改文件立即生效）；
// 目录未注入或加载失败返回空串并记日志——技能是增强能力，不阻断对话。
func aiSkillsSystemPart(dir string) string {
	if dir == "" {
		return ""
	}
	skills, err := ai.LoadSkills(dir, ai.LoadDisabled(dir))
	if err != nil {
		log.Printf("读取 AI 技能失败: %v", err)
		return ""
	}
	return ai.SkillsPrompt(skills)
}

// aiRunSearch 执行一次 web_search：解析参数 → 调搜索后端 → 文本化回喂。
// 参数错误与搜索失败都按「工具执行失败」前缀回喂（前端卡片按该前缀标红，
// 模型可换关键词重试），不中断回合。
func aiRunSearch(ctx context.Context, sp ai.SearchProvider, call ai.ToolCall) (string, bool) {
	var args struct {
		Query string `json:"query"`
		Count int    `json:"count"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return "工具执行失败: web_search 需要字符串参数 query（搜索词），count 可选（1-10）", false
	}
	results, err := sp.Search(ctx, args.Query, args.Count)
	if err != nil {
		return fmt.Sprintf("工具执行失败: %v", err), false
	}
	return truncateToolResult(ai.FormatSearchResults(args.Query, results), aiToolResultMax), true
}

// marshalToolCalls assistant 的工具调用数组 → wire JSON（空数组返回空串，
// 落库时存 NULL）。
func marshalToolCalls(calls []ai.ToolCall) string {
	if len(calls) == 0 {
		return ""
	}
	data, err := json.Marshal(calls)
	if err != nil {
		return ""
	}
	return string(data)
}

// truncateToolResult 超长结果截断并标注（保住上下文预算；list_tasks 全量
// 200 条的 JSON 足有几十 KB）。
func truncateToolResult(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + fmt.Sprintf("\n…（已截断，原文 %d 字符）", len(s))
}

// aiSystemPrompt 组装 system 提示：用户人设优先，空则内置默认；工具使用
// 说明与任务上下文快照由 aiGenerate 追加。
func aiSystemPrompt(cfg *store.AIConfig) string {
	if persona := strings.TrimSpace(cfg.Persona); persona != "" {
		return persona
	}
	return aiDefaultPersona
}

// aiContextSnapshot 任务上下文快照（M4）：模型不查库就知道体量与字段清单。
// 统计失败返回空串——对话不被统计故障阻塞。
func aiContextSnapshot(repo *store.TaskRepo) string {
	stats, err := repo.Stats(time.Now())
	if err != nil {
		return ""
	}
	fields, _ := repo.ListFields()
	return aiFormatContext(stats, fields)
}

// aiFormatContext 纯格式化（测试点）：概览一行 + 字段清单一行。
func aiFormatContext(stats *store.TaskStats, fields []*store.Field) string {
	if stats == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "当前待办概览：未归档 %d 条、未完成 %d 条（今日到期 %d、已逾期 %d、高优先级 %d），已完成 %d 条。",
		stats.Total, stats.Active, stats.DueToday, stats.Overdue, stats.ByPriority[3], stats.Completed)
	if len(fields) > 0 {
		b.WriteString("\n自定义字段：")
		for i, f := range fields {
			if i > 0 {
				b.WriteString("；")
			}
			b.WriteString(f.Name)
			b.WriteString("(" + string(f.Type))
			if choices := f.Choices(); len(choices) > 0 {
				b.WriteString(": " + strings.Join(choices, "|"))
			}
			b.WriteString(")")
		}
		b.WriteString("。任务工具的 values 参数以字段名为键。")
	}
	return b.String()
}

// aiTrimMessages 上下文裁剪（M4）：历史超过预算时从最旧开始丢；丢完的首条
// 不能是孤儿 tool 消息（工具结果必须紧跟其 assistant 调用，各家协议都会拒）。
func aiTrimMessages(msgs []ai.Message) []ai.Message {
	if len(msgs) <= aiContextMaxMessages {
		return msgs
	}
	trimmed := msgs[len(msgs)-aiContextMaxMessages:]
	for len(trimmed) > 0 && trimmed[0].Role == ai.RoleTool {
		trimmed = trimmed[1:]
	}
	return trimmed
}

// aiAttachmentTextMax 单个文本附件内联进消息的正文字符上限（超长截断）。
const aiAttachmentTextMax = 40000

// aiUserMessageFrom 把一条 user 消息转成统一消息（2026-12-15 聊天附件）：
// 原文本为底，文本附件追加「【附件：名】+ 代码块正文」（单文件截 40k 字符），
// 其余二进制附件注明落盘路径（模型可经 run_command 按路径读取），图片读盘
// 填 Images（多模态内容，三协议适配器转各家格式）。文件缺失/读取失败以
// 文字提示代替，不中断回合。aiConvertMessages 的历史回放走同一函数，保证
// 当轮与回放对模型呈现一致。
func aiUserMessageFrom(repo *store.TaskRepo, m *store.AIMessage) ai.Message {
	out := ai.Message{Role: ai.RoleUser, Content: m.Content}
	attachments := store.UnmarshalChatAttachments(m.AttachmentsJSON)
	for _, att := range attachments {
		switch {
		case att.Kind == store.ChatAttachmentImage:
			data, err := repo.ReadChatAttachmentBytes(m.SessionID, att)
			if err != nil {
				out.Content += fmt.Sprintf("\n\n（图片附件 %s 读取失败，已忽略）", att.FileName)
				continue
			}
			out.Images = append(out.Images, ai.MessageImage{MIME: att.Mime, Data: data})
		case store.IsTextAttachment(att.FileName, att.Mime):
			text, err := repo.ReadChatAttachmentText(m.SessionID, att)
			if err != nil {
				out.Content += fmt.Sprintf("\n\n（文本附件 %s 读取失败，已忽略）", att.FileName)
				continue
			}
			if text == "" {
				// 嗅探判为二进制：与二进制附件同一出口
				if path, perr := repo.ChatAttachmentPath(m.SessionID, att.StoredName); perr == nil {
					out.Content += fmt.Sprintf("\n\n【附件：%s】已保存到 %s，可用工具按路径读取。", att.FileName, path)
				}
				continue
			}
			if len(text) > aiAttachmentTextMax {
				text = text[:aiAttachmentTextMax] + fmt.Sprintf("\n…（已截断，原文 %d 字符）", len(text))
			}
			out.Content += fmt.Sprintf("\n\n【附件：%s】\n```\n%s\n```", att.FileName, text)
		default:
			if path, err := repo.ChatAttachmentPath(m.SessionID, att.StoredName); err == nil {
				out.Content += fmt.Sprintf("\n\n【附件：%s】已保存到 %s，可用工具按路径读取。", att.FileName, path)
			}
		}
	}
	return out
}

// aiConvertMessages 持久化历史 → 统一消息（完整回放：user 文本与附件、
// assistant 文本与工具调用数组、tool 结果——多轮 agent 的历史正确性靠它）。
func aiConvertMessages(repo *store.TaskRepo, history []*store.AIMessage) []ai.Message {
	out := make([]ai.Message, 0, len(history))
	for _, m := range history {
		switch m.Role {
		case store.AIRoleUser:
			out = append(out, aiUserMessageFrom(repo, m))
		case store.AIRoleAssistant:
			msg := ai.Message{Role: ai.RoleAssistant, Content: m.Content}
			if m.ToolCallsJSON != "" {
				var calls []ai.ToolCall
				if err := json.Unmarshal([]byte(m.ToolCallsJSON), &calls); err == nil {
					msg.ToolCalls = calls
				}
			}
			if msg.Content != "" || len(msg.ToolCalls) > 0 {
				out = append(out, msg)
			}
		case store.AIRoleTool:
			out = append(out, ai.Message{
				Role: ai.RoleTool, Content: m.Content,
				ToolCallID: m.ToolCallID, ToolName: m.ToolName,
			})
		}
	}
	return out
}

// aiCancelAll 取消一切生成（Run 退出路径；先于 db.Close 执行）。
func aiCancelAll() {
	aiCancelSession("")
}
