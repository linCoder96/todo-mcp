// voice_extract.go 实现「语音转写文本 → 候选任务」的 AI 提取核心（2026-12-28）。
// 与聊天记录提取（guiweb/ai_extract.go）和聊天引擎（ai.go 多轮 function
// calling）完全独立：单次 StreamChat 聚合，无工具声明、无会话、不落库。
//
// 落点：本包无 wails 依赖，供桌面（guiweb Wails 绑定）与移动端（app/mobile
// HTTP 端点）共用同一实现，避免 app/mobile → app/guiweb 的依赖倒置。
// 决策见 .docs/2026-12-28-voice-input-confirm/requirements.md：口语单独提示词，
// 候选只含 title/dueAt（不携带优先级），AI 未配置/失败由前端降级规则解析。
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// VoiceMaxChars 语音转写文本的输入上限（字符）：口语通常很短，超长文本既
// 不合语义也拖慢模型；前端同口径兜底，这里拒绝。
const VoiceMaxChars = 2000

// VoiceMaxCandidates 语音候选上限：口语通常 1 条，提示词约束少量拆分，
// 解析层再截断兜底。
const VoiceMaxCandidates = 10

// VoiceExtractTimeout 单发语音提取的最长等待。
const VoiceExtractTimeout = 2 * time.Minute

// VoiceCandidate 语音提取出的候选任务（wire 形状）。DueAt 为 UTC epoch
// 毫秒；nil = 模型未识别出明确截止时间。与 guiweb.ChatImportCandidateDTO
// 字段同口径（title/dueAt），不携带优先级（决策：口语「!!」优先级仅规则
// 解析降级路径保留）。
type VoiceCandidate struct {
	Title string `json:"title"`
	DueAt *int64 `json:"dueAt"`
}

// ValidateVoiceText 校验并返回 trim 后的语音转写文本：空/超长直接报错。
func ValidateVoiceText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("没有识别到语音内容")
	}
	if len([]rune(text)) > VoiceMaxChars {
		return "", fmt.Errorf("语音转写内容过长（超过 %d 字），请缩短后重试", VoiceMaxChars)
	}
	return text, nil
}

// voiceWeekdayNames 周几中文名，下标对齐 time.Weekday（周日=0）。
var voiceWeekdayNames = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// VoiceExtractSystemPrompt 构造口语语音提取系统提示（与聊天记录提取提示词
// 分开维护）。注入当前本地时刻（含周几），模型才能把「明天下午三点」等
// 相对时间换算成绝对时间；明确要求不要过度拆分（口语通常只有一件事）。
func VoiceExtractSystemPrompt(now time.Time) string {
	return `你是待办提取助手。用户会通过语音说出一句话（下面给出的是语音转写文本），请提取其中明确的待办事项，以 JSON 数组输出，不要输出数组以外的任何文字。
要求：
1. 每个元素形如 {"title":"任务标题","dueAt":"截止时间或 null"}；
2. title 用简练的中文动宾短语（不超过 30 字），去掉「嗯/那个/帮我记一下」等口语填充词，保留关键对象与数量；
3. dueAt 用 ISO 8601 格式（如 2026-12-29T15:00:00+08:00）；「明天/周三下午3点」等相对时间按当前时刻换算；没有明确时间的填 null，不要臆测；
4. 一段话通常只有一件事，不要过度拆分；只有明显包含多件独立事项时才输出多条；
5. 最多 10 条，按说话顺序排列。
当前时间：` + now.Format("2006-01-02 15:04") + "（" + voiceWeekdayNames[int(now.Weekday())] + `，本地时区）。`
}

// voiceExtractRaw 对应模型输出的单个数组元素（dueAt 为字符串或 null）。
type voiceExtractRaw struct {
	Title string  `json:"title"`
	DueAt *string `json:"dueAt"`
}

// voiceDueFormats dueAt 字符串的容忍格式：ISO 8601（带时区）→ 秒级/分级
// 本地时间 → 纯日期（本地时区零点）。都不中则按「无截止」处理，不报错。
var voiceDueFormats = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
}

// ParseVoiceExtractReply 解析模型回复为语音候选列表。模型可能包裹 ```json
// 围栏或夹杂说明文字，故先整串尝试、失败再截取首个 [ 到末个 ] 的片段解析。
// title 空白丢弃；候选超上限截断；JSON 结构非法返回错误（前端会降级规则解析）。
func ParseVoiceExtractReply(raw string, now time.Time) ([]VoiceCandidate, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("模型未返回内容，请重试")
	}
	var items []voiceExtractRaw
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
	out := make([]VoiceCandidate, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		c := VoiceCandidate{Title: title}
		if it.DueAt != nil {
			for _, f := range voiceDueFormats {
				if t, err := time.ParseInLocation(f, strings.TrimSpace(*it.DueAt), time.Local); err == nil {
					ms := t.UnixMilli()
					c.DueAt = &ms
					break
				}
			}
		}
		out = append(out, c)
		if len(out) >= VoiceMaxCandidates {
			break
		}
	}
	return out, nil
}

// ExtractVoiceTasks 把一段语音转写文本交给给定 provider，提取候选任务。
// 输入校验失败 / 模型调用失败 / 回复非法均返回错误，由调用方包装给前端
// 提示（前端收到错误后降级规则解析）。
func ExtractVoiceTasks(ctx context.Context, provider Provider, text string, now time.Time) ([]VoiceCandidate, error) {
	text, err := ValidateVoiceText(text)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, errors.New("AI 模型未配置")
	}
	msg, _, err := provider.StreamChat(ctx, ChatRequest{
		System:   VoiceExtractSystemPrompt(now),
		Messages: []Message{{Role: RoleUser, Content: text}},
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("提取失败: %w", err)
	}
	return ParseVoiceExtractReply(msg.Content, now)
}
