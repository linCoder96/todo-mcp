package guiweb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"todo-mcp/app/ai"
	"todo-mcp/app/store"
)

// aiConfigFixture 最小可用模型配置（openai 兼容协议允许空 key，见
// store.AIConfig.Ready），仅供提取端点走通 guard 与装配路径。
func aiConfigFixture() store.AIConfig {
	return store.AIConfig{Protocol: "openai", Model: "test-model"}
}

// fakeProvider 提取路径的 fake provider：返回预置回复或错误，并捕获请求
// 供断言（system 提示含当前时刻、user 消息原样透传）。
type fakeProvider struct {
	reply    string
	err      error
	lastReq  ai.ChatRequest
	protocol string
}

func (f *fakeProvider) Protocol() string { return f.protocol }

func (f *fakeProvider) StreamChat(ctx context.Context, req ai.ChatRequest, onDelta func(ai.StreamDelta) error) (ai.Message, string, error) {
	f.lastReq = req
	if f.err != nil {
		return ai.Message{}, "", f.err
	}
	return ai.Message{Role: ai.RoleAssistant, Content: f.reply}, "stop", nil
}

func TestParseExtractReply_FencedJSON(t *testing.T) {
	raw := "```json\n" + `[
		{"title":"明天 18:00 前交周报","dueAt":"2026-12-24T18:00:00+08:00"},
		{"title":"采购年会礼品","dueAt":null},
		{"title":"  ","dueAt":null}
	]` + "\n```"
	got, err := parseExtractReply(raw, time.Now())
	if err != nil {
		t.Fatalf("围栏 JSON 应解析成功: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("空白标题应被丢弃，得 %d 条: %+v", len(got), got)
	}
	if got[0].Title != "明天 18:00 前交周报" || got[0].DueAt == nil {
		t.Fatalf("第 1 条标题/截止不符: %+v", got[0])
	}
	want := time.Date(2026, 12, 24, 18, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	if *got[0].DueAt != want {
		t.Fatalf("dueAt 应为 %d，得 %d", want, *got[0].DueAt)
	}
	if got[1].DueAt != nil {
		t.Fatalf("null dueAt 应保持 nil: %+v", got[1])
	}
}

func TestParseExtractReply_ProseAroundJSON(t *testing.T) {
	raw := "好的，以下是从聊天记录中提取的任务：\n" +
		`[{"title":"周五前提交合同","dueAt":"2026-12-25 09:30"},{"title":"回复客户邮件","dueAt":"2026-12-26T10:15"},{"title":"整理纪要","dueAt":"bad-time"}]` +
		"\n希望对你有帮助。"
	got, err := parseExtractReply(raw, time.Now())
	if err != nil {
		t.Fatalf("夹杂说明文字应容忍: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("应得 3 条，得 %d: %+v", len(got), got)
	}
	want := time.Date(2026, 12, 25, 9, 30, 0, 0, time.Local).UnixMilli()
	if *got[0].DueAt != want {
		t.Fatalf("本地时间 dueAt 应为 %d，得 %d", want, *got[0].DueAt)
	}
	wantMinute := time.Date(2026, 12, 26, 10, 15, 0, 0, time.Local).UnixMilli()
	if *got[1].DueAt != wantMinute {
		t.Fatalf("分钟级 ISO dueAt 应为 %d，得 %d", wantMinute, *got[1].DueAt)
	}
	if got[2].DueAt != nil {
		t.Fatalf("非法时间串应降级为无截止: %+v", got[2])
	}
}

func TestParseExtractReply_Invalid(t *testing.T) {
	for _, raw := range []string{"", "抱歉，我无法处理。", `[{"title": 123}]`} {
		if _, err := parseExtractReply(raw, time.Now()); err == nil {
			t.Fatalf("非法回复 %q 应报错", raw)
		}
	}
}

func TestParseExtractReply_Cap(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("[")
	for i := range 25 {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"title":"任务%d","dueAt":null}`, i)
	}
	sb.WriteString("]")
	got, err := parseExtractReply(sb.String(), time.Now())
	if err != nil {
		t.Fatalf("超量列表应截断而非报错: %v", err)
	}
	if len(got) != aiMaxChatImportCandidates {
		t.Fatalf("候选应截断到 %d 条，得 %d", aiMaxChatImportCandidates, len(got))
	}
}

func TestAIExtractChatTasks_EndToEnd(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.repo.SaveAIConfig(aiConfigFixturePtr()); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	fake := &fakeProvider{reply: `[{"title":"明天交周报","dueAt":"2026-12-24T18:00:00+08:00"},{"title":" 闲聊一条 ","dueAt":null}]`}
	orig := aiNewProviderForExtract
	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) { return fake, nil }
	t.Cleanup(func() { aiNewProviderForExtract = orig })

	got, err := svc.AIExtractChatTasks("张三：明天记得交周报\n李四：收到")
	if err != nil {
		t.Fatalf("提取应成功: %v", err)
	}
	if len(got) != 2 || got[0].Title != "明天交周报" {
		t.Fatalf("候选不符: %+v", got)
	}
	if !strings.Contains(fake.lastReq.System, "当前时间：") {
		t.Fatalf("system 提示应注入当前时刻: %.80s", fake.lastReq.System)
	}
	if fake.lastReq.Messages[0].Content != "张三：明天记得交周报\n李四：收到" {
		t.Fatalf("user 消息应原样透传: %q", fake.lastReq.Messages[0].Content)
	}
}

func TestAIExtractChatTasks_Guards(t *testing.T) {
	svc, _ := newTestService(t)

	// 未配置模型。
	if _, err := svc.AIExtractChatTasks("内容"); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("未配置模型应报配置错误，得 %v", err)
	}
	if err := svc.repo.SaveAIConfig(aiConfigFixturePtr()); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	if _, err := svc.AIExtractChatTasks("   "); err == nil {
		t.Fatal("空白输入应报错")
	}
	long := strings.Repeat("字", aiMaxChatImportChars+1)
	_, err := svc.AIExtractChatTasks(long)
	if err == nil || !strings.Contains(err.Error(), "过长") {
		t.Fatalf("超长输入应报错，得 %v", err)
	}

	// provider 构造失败透传。
	orig := aiNewProviderForExtract
	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) { return nil, errors.New("协议未知") }
	t.Cleanup(func() { aiNewProviderForExtract = orig })
	if _, err := svc.AIExtractChatTasks("内容"); err == nil || !strings.Contains(err.Error(), "协议未知") {
		t.Fatalf("provider 构造失败应透传，得 %v", err)
	}

	// 模型调用失败包装为可读错误。
	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) { return &fakeProvider{err: errors.New("连接超时")}, nil }
	if _, err := svc.AIExtractChatTasks("内容"); err == nil || !strings.Contains(err.Error(), "提取失败") {
		t.Fatalf("模型调用失败应包装，得 %v", err)
	}
}

func TestAIExtractSystemPrompt_InjectsNow(t *testing.T) {
	now := time.Date(2026, 12, 23, 14, 30, 0, 0, time.Local)
	prompt := aiExtractSystemPrompt(now)
	if !strings.Contains(prompt, "2026-12-23 14:30（周三") {
		t.Fatalf("提示应含当前时刻与周几: %.120s", prompt)
	}
	if !strings.Contains(prompt, `"dueAt"`) {
		t.Fatal("提示应约定 dueAt 字段")
	}
}

func aiConfigFixturePtr() *store.AIConfig {
	c := aiConfigFixture()
	return &c
}
