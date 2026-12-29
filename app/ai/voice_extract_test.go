package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// voiceFakeProvider 语音提取测试用 fake provider（记录请求、返回预置回复）。
type voiceFakeProvider struct {
	reply   string
	err     error
	lastReq ChatRequest
}

func (f *voiceFakeProvider) Protocol() string { return "openai" }

func (f *voiceFakeProvider) StreamChat(_ context.Context, req ChatRequest, _ func(StreamDelta) error) (Message, string, error) {
	f.lastReq = req
	if f.err != nil {
		return Message{}, "", f.err
	}
	return Message{Role: RoleAssistant, Content: f.reply}, FinishStop, nil
}

func TestVoiceExtractSystemPrompt_InjectsNow(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 5, 0, 0, time.Local)
	prompt := VoiceExtractSystemPrompt(now)
	if !strings.Contains(prompt, "2026-12-28 09:05（周一") {
		t.Fatalf("提示应含当前时刻与周几: %.160s", prompt)
	}
	if !strings.Contains(prompt, `"dueAt"`) {
		t.Fatal("提示应约定 dueAt 字段")
	}
	if !strings.Contains(prompt, "不要过度拆分") {
		t.Fatal("口语提示词应约束不要过度拆分")
	}
}

func TestValidateVoiceText(t *testing.T) {
	if got, err := ValidateVoiceText("  明天交周报  "); err != nil || got != "明天交周报" {
		t.Fatalf("正常文本应 trim 返回，得 %q, %v", got, err)
	}
	if _, err := ValidateVoiceText("   "); err == nil {
		t.Fatal("空白文本应报错")
	}
	if _, err := ValidateVoiceText(strings.Repeat("字", VoiceMaxChars+1)); err == nil || !strings.Contains(err.Error(), "过长") {
		t.Fatalf("超长文本应报错，得 %v", err)
	}
}

func TestParseVoiceExtractReply_FencedAndBlank(t *testing.T) {
	raw := "```json\n" + `[
		{"title":"明天18:00前交周报","dueAt":"2026-12-29T18:00:00+08:00"},
		{"title":"采购礼品","dueAt":null},
		{"title":"  ","dueAt":null}
	]` + "\n```"
	got, err := ParseVoiceExtractReply(raw, time.Now())
	if err != nil {
		t.Fatalf("围栏 JSON 应解析成功: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("空白标题应被丢弃，得 %d 条: %+v", len(got), got)
	}
	want := time.Date(2026, 12, 29, 18, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	if got[0].DueAt == nil || *got[0].DueAt != want {
		t.Fatalf("dueAt 应为 %d，得 %+v", want, got[0])
	}
	if got[1].DueAt != nil {
		t.Fatalf("null dueAt 应保持 nil: %+v", got[1])
	}
}

func TestParseVoiceExtractReply_ProseAroundJSON(t *testing.T) {
	raw := "好的，提取到以下待办：\n" +
		`[{"title":"周五前提交合同","dueAt":"2026-12-25 09:30"},{"title":"回复邮件","dueAt":"bad-time"}]` +
		"\n请确认。"
	got, err := ParseVoiceExtractReply(raw, time.Now())
	if err != nil {
		t.Fatalf("夹杂说明文字应容忍: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应得 2 条，得 %d: %+v", len(got), got)
	}
	want := time.Date(2026, 12, 25, 9, 30, 0, 0, time.Local).UnixMilli()
	if got[0].DueAt == nil || *got[0].DueAt != want {
		t.Fatalf("本地时间 dueAt 应为 %d，得 %+v", want, got[0])
	}
	if got[1].DueAt != nil {
		t.Fatalf("非法时间串应降级为无截止: %+v", got[1])
	}
}

func TestParseVoiceExtractReply_InvalidAndCap(t *testing.T) {
	for _, raw := range []string{"", "抱歉，我无法处理。", `[{"title": 123}]`} {
		if _, err := ParseVoiceExtractReply(raw, time.Now()); err == nil {
			t.Fatalf("非法回复 %q 应报错", raw)
		}
	}
	var sb strings.Builder
	sb.WriteString("[")
	for i := range VoiceMaxCandidates + 5 {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"title":"任务%d","dueAt":null}`, i)
	}
	sb.WriteString("]")
	got, err := ParseVoiceExtractReply(sb.String(), time.Now())
	if err != nil {
		t.Fatalf("超量列表应截断而非报错: %v", err)
	}
	if len(got) != VoiceMaxCandidates {
		t.Fatalf("候选应截断到 %d 条，得 %d", VoiceMaxCandidates, len(got))
	}
}

func TestExtractVoiceTasks(t *testing.T) {
	fake := &voiceFakeProvider{reply: `[{"title":"交周报","dueAt":null}]`}
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	got, err := ExtractVoiceTasks(context.Background(), fake, "  明天记得交周报  ", now)
	if err != nil {
		t.Fatalf("提取应成功: %v", err)
	}
	if len(got) != 1 || got[0].Title != "交周报" {
		t.Fatalf("候选不符: %+v", got)
	}
	if !strings.Contains(fake.lastReq.System, "当前时间：") {
		t.Fatalf("system 提示应注入当前时刻: %.80s", fake.lastReq.System)
	}
	if fake.lastReq.Messages[0].Content != "明天记得交周报" {
		t.Fatalf("user 消息应透传 trim 后文本: %q", fake.lastReq.Messages[0].Content)
	}

	if _, err := ExtractVoiceTasks(context.Background(), &voiceFakeProvider{err: errors.New("连接超时")}, "内容", now); err == nil || !strings.Contains(err.Error(), "提取失败") {
		t.Fatalf("模型调用失败应包装，得 %v", err)
	}
	if _, err := ExtractVoiceTasks(context.Background(), nil, "内容", now); err == nil {
		t.Fatal("nil provider 应报错")
	}
}
