// ai_extract.go 实现「从 IM 聊天记录导入任务」的 AI 提取端点（2026-12-23）。
// 与聊天引擎（ai.go 的多轮 function calling）完全独立：单发 StreamChat 聚合，
// 无工具声明、无会话、不落 ai_messages 表——一次请求换一份 JSON 候选列表。
//
// 交互契约见 .docs/2026-12-23-chat-import-tasks/requirements.md：入口在任务
// 清单顶栏（前端 ChatImportDialog.vue），候选卡片勾选确认后前端逐条走
// CreateTask；AI 未配置时由前端禁用提取，这里再兜一层错误。
package guiweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"todo-mcp/app/ai"
)

// ChatImportCandidateDTO 提取出的候选任务（wire 形状）。DueAt 为 UTC epoch
// 毫秒；nil = 模型未识别出明确截止时间（前端卡片显示「无截止」）。
type ChatImportCandidateDTO struct {
	Title string `json:"title"`
	DueAt *int64 `json:"dueAt"`
}

// aiMaxChatImportChars 输入上限（字符）：超长记录让模型注意力涣散且慢，
// 前端同口径计数截断提示，这里兜底拒绝。
const aiMaxChatImportChars = 20000

// aiMaxChatImportCandidates 候选上限：提示词约束 ≤20 条，解析层再截断兜底
// （模型偶尔无视条数约束）。
const aiMaxChatImportCandidates = 20

// aiExtractTimeout 单发提取的最长等待。长聊天记录 + 慢模型场景下 30 秒的
// aiTestTimeout 可能不够，放宽到 2 分钟。
const aiExtractTimeout = 2 * time.Minute

// aiNewProviderForExtract provider 构造 seam：仅供提取路径，测试可替换成
// fake；不与 ai.go 的聊天引擎共用，避免影响其行为。
var aiNewProviderForExtract = ai.NewProvider

// AIExtractChatTasks 把一段 IM 聊天记录交给配置的模型，提取候选任务列表。
// 未配置模型 / 输入为空 / 超长直接报错；模型或解析失败报可读错误由前端
// toast，用户可重试。
func (s *TaskService) AIExtractChatTasks(text string) ([]*ChatImportCandidateDTO, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("请先粘贴聊天记录")
	}
	if len([]rune(text)) > aiMaxChatImportChars {
		return nil, fmt.Errorf("聊天记录过长（超过 %d 字），请分批粘贴提取", aiMaxChatImportChars)
	}
	cfg, err := s.repo.LoadAIConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("未配置 AI 模型，请先在设置页配置模型后再提取")
	}
	provider, err := aiNewProviderForExtract(aiProviderConfig(cfg))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), aiExtractTimeout)
	defer cancel()
	msg, _, err := provider.StreamChat(ctx, ai.ChatRequest{
		System:   aiExtractSystemPrompt(time.Now()),
		Messages: []ai.Message{{Role: ai.RoleUser, Content: text}},
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("提取失败: %w", err)
	}
	return parseExtractReply(msg.Content, time.Now())
}

// aiWeekdayNames 周几中文名，下标对齐 time.Weekday（周日=0）。
var aiWeekdayNames = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// aiExtractSystemPrompt 构造提取系统提示。注入当前本地时刻（含周几），
// 模型才能把「明天/周三下午3点」这类相对时间换算成绝对时间。
func aiExtractSystemPrompt(now time.Time) string {
	return `你是待办提取助手。用户会粘贴一段 IM 聊天记录，请只提取其中明确的行动项（谁需要在什么时间前完成什么事），以 JSON 数组输出，不要输出数组以外的任何文字。
要求：
1. 每个元素形如 {"title":"任务标题","dueAt":"截止时间或 null"}；
2. title 用简练的中文动宾短语（不超过 30 字），保留关键对象与数量，指代按上下文还原；
3. dueAt 用 ISO 8601 格式（如 2026-12-24T18:00:00+08:00）；「明天/周三下午3点」等相对时间按当前时刻换算；记录里没有明确时间的填 null，不要臆测；
4. 闲聊、表情、客套、无行动诉求的内容一律忽略；同一件事被多人重复提及只输出一条；
5. 最多 20 条，按聊天记录中的出现顺序排列。
当前时间：` + now.Format("2006-01-02 15:04") + "（" + aiWeekdayNames[int(now.Weekday())] + `，本地时区）。`
}

// chatImportRaw 对应模型输出的单个数组元素（dueAt 为字符串或 null）。
type chatImportRaw struct {
	Title string  `json:"title"`
	DueAt *string `json:"dueAt"`
}

// aiDueFormats dueAt 字符串的容忍格式：ISO 8601（带时区）→ 秒级/分级本地
// 时间 → 纯日期（本地时区零点）。都不中则按「无截止」处理，不报错。
var aiDueFormats = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
}

// parseExtractReply 解析模型回复为候选列表。模型可能包裹 ```json 围栏或
// 夹杂说明文字，故先整串尝试、失败再截取首个 [ 到末个 ] 的片段解析。
// title 空白丢弃；候选超上限截断；JSON 结构非法返回错误（前端提示重试）。
func parseExtractReply(raw string, now time.Time) ([]*ChatImportCandidateDTO, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("模型未返回内容，请重试")
	}
	var items []chatImportRaw
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		start := strings.Index(raw, "[")
		end := strings.LastIndex(raw, "]")
		if start < 0 || end <= start {
			return nil, errors.New("模型未返回有效的任务列表，请重试")
		}
		if err := json.Unmarshal([]byte(raw[start:end+1]), &items); err != nil {
			return nil, errors.New("模型未返回有效的任务列表，请重试")
		}
	}
	out := make([]*ChatImportCandidateDTO, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		c := &ChatImportCandidateDTO{Title: title}
		if it.DueAt != nil {
			for _, f := range aiDueFormats {
				if t, err := time.ParseInLocation(f, strings.TrimSpace(*it.DueAt), time.Local); err == nil {
					ms := t.UnixMilli()
					c.DueAt = &ms
					break
				}
			}
		}
		out = append(out, c)
		if len(out) >= aiMaxChatImportCandidates {
			break
		}
	}
	return out, nil
}
