package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"todo-mcp/app/ai"
	"todo-mcp/app/store"
)

// mobileVoiceFakeProvider 语音提取端点测试用 fake provider。
type mobileVoiceFakeProvider struct {
	reply   string
	err     error
	lastReq ai.ChatRequest
}

func (f *mobileVoiceFakeProvider) Protocol() string { return "openai" }

func (f *mobileVoiceFakeProvider) StreamChat(_ context.Context, req ai.ChatRequest, _ func(ai.StreamDelta) error) (ai.Message, string, error) {
	f.lastReq = req
	if f.err != nil {
		return ai.Message{}, "", f.err
	}
	return ai.Message{Role: ai.RoleAssistant, Content: f.reply}, ai.FinishStop, nil
}

// configVoiceAI 给测试库写入可用模型配置并替换 provider seam。
func configVoiceAI(t *testing.T, srv *Server, fake *mobileVoiceFakeProvider) {
	t.Helper()
	if err := srv.repo.SaveAIConfig(&store.AIConfig{Protocol: "openai", Model: "test-model"}); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	orig := aiNewProviderForVoice
	aiNewProviderForVoice = func(ai.ProviderConfig) (ai.Provider, error) { return fake, nil }
	t.Cleanup(func() { aiNewProviderForVoice = orig })
}

func TestAIExtractVoiceEndpoint(t *testing.T) {
	srv, token := newTestServer(t)
	fake := &mobileVoiceFakeProvider{reply: `[{"title":"明天交周报","dueAt":"2026-12-29T18:00:00+08:00"},{"title":"  ","dueAt":null}]`}
	configVoiceAI(t, srv, fake)

	resp, data := httpDo(t, "POST", apiURL(srv, token, "/api/ai-extract"), token, map[string]string{"text": "  明天记得交周报  "})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("提取应 200，实际 %d body=%s", resp.StatusCode, data)
	}
	var out struct {
		Candidates []ai.VoiceCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(out.Candidates) != 1 || out.Candidates[0].Title != "明天交周报" || out.Candidates[0].DueAt == nil {
		t.Fatalf("候选不符: %+v", out.Candidates)
	}
	if fake.lastReq.Messages[0].Content != "明天记得交周报" {
		t.Fatalf("user 消息应透传 trim 后文本: %q", fake.lastReq.Messages[0].Content)
	}
	if !strings.Contains(fake.lastReq.System, "当前时间：") {
		t.Fatalf("语音提示应注入当前时刻: %.80s", fake.lastReq.System)
	}
}

func TestAIExtractVoiceEndpoint_Errors(t *testing.T) {
	srv, token := newTestServer(t)
	post := func(text string) (*http.Response, []byte) {
		return httpDo(t, "POST", apiURL(srv, token, "/api/ai-extract"), token, map[string]string{"text": text})
	}

	// 未配置模型 → 400 明确错误。
	resp, data := post("交周报")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(data), "未配置") {
		t.Fatalf("未配置应 400 且含「未配置」，实际 %d body=%s", resp.StatusCode, data)
	}
	// 空白文本 → 400。
	resp, data = post("   ")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("空白文本应 400，实际 %d body=%s", resp.StatusCode, data)
	}
	// 模型调用失败 → 500 透传可读错误。
	configVoiceAI(t, srv, &mobileVoiceFakeProvider{err: errors.New("连接超时")})
	resp, data = post("交周报")
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(data), "提取失败") {
		t.Fatalf("模型失败应 500 且含「提取失败」，实际 %d body=%s", resp.StatusCode, data)
	}
	// 错误请求体 → 400。
	resp, _ = httpDo(t, "POST", apiURL(srv, token, "/api/ai-extract"), token, "not-an-object")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法请求体应 400，实际 %d", resp.StatusCode)
	}
}
