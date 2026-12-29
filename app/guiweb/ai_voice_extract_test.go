package guiweb

import (
	"errors"
	"strings"
	"testing"

	"todo-mcp/app/ai"
	"todo-mcp/app/store"
)

// aiConfigReadyFixture 齐备的模型配置（openai 兼容允许空 key）。
func aiConfigReadyFixture() *store.AIConfig {
	return &store.AIConfig{Protocol: "openai", Model: "test-model"}
}

func TestAIExtractVoiceTasks_EndToEnd(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.repo.SaveAIConfig(aiConfigReadyFixture()); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	fake := &fakeProvider{reply: `[{"title":"明天交周报","dueAt":"2026-12-29T18:00:00+08:00"},{"title":"  ","dueAt":null}]`}
	orig := aiNewProviderForExtract
	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) { return fake, nil }
	t.Cleanup(func() { aiNewProviderForExtract = orig })

	got, err := svc.AIExtractVoiceTasks("  明天记得交周报  ")
	if err != nil {
		t.Fatalf("语音提取应成功: %v", err)
	}
	if len(got) != 1 || got[0].Title != "明天交周报" || got[0].DueAt == nil {
		t.Fatalf("候选不符: %+v", got)
	}
	if !strings.Contains(fake.lastReq.System, "当前时间：") {
		t.Fatalf("语音提示应注入当前时刻: %.80s", fake.lastReq.System)
	}
	if !strings.Contains(fake.lastReq.System, "不要过度拆分") {
		t.Fatalf("应使用独立口语提示词: %.80s", fake.lastReq.System)
	}
	if fake.lastReq.Messages[0].Content != "明天记得交周报" {
		t.Fatalf("user 消息应透传 trim 后文本: %q", fake.lastReq.Messages[0].Content)
	}
}

func TestAIExtractVoiceTasks_Guards(t *testing.T) {
	svc, _ := newTestService(t)
	if _, err := svc.AIExtractVoiceTasks("内容"); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("未配置模型应报配置错误，得 %v", err)
	}
	if err := svc.repo.SaveAIConfig(aiConfigReadyFixture()); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	if _, err := svc.AIExtractVoiceTasks("   "); err == nil {
		t.Fatal("空白输入应报错")
	}
	if _, err := svc.AIExtractVoiceTasks(strings.Repeat("字", ai.VoiceMaxChars+1)); err == nil || !strings.Contains(err.Error(), "过长") {
		t.Fatalf("超长输入应报错，得 %v", err)
	}

	orig := aiNewProviderForExtract
	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) { return nil, errors.New("协议未知") }
	t.Cleanup(func() { aiNewProviderForExtract = orig })
	if _, err := svc.AIExtractVoiceTasks("内容"); err == nil || !strings.Contains(err.Error(), "协议未知") {
		t.Fatalf("provider 构造失败应透传，得 %v", err)
	}

	aiNewProviderForExtract = func(ai.ProviderConfig) (ai.Provider, error) {
		return &fakeProvider{err: errors.New("连接超时")}, nil
	}
	if _, err := svc.AIExtractVoiceTasks("内容"); err == nil || !strings.Contains(err.Error(), "提取失败") {
		t.Fatalf("模型调用失败应包装，得 %v", err)
	}
}
