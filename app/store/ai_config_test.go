// ai_config（GUI 内置 AI 的模型接入配置）读写测试：临时库验证回路，不碰真实数据。
package store

import (
	"path/filepath"
	"testing"
)

func TestAIConfigRoundTrip(t *testing.T) {
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)

	// 从未保存过 = 未配置
	cfg, err := repo.LoadAIConfig()
	if err != nil {
		t.Fatalf("无行应无错: %v", err)
	}
	if cfg != nil {
		t.Fatalf("无行应返回 nil，实际 %+v", cfg)
	}

	// 写入后读回一致（含人设与扩展参数；UpdatedAt 由 store 写入）
	want := &AIConfig{
		Protocol: AIProtocolOpenAI, BaseURL: "https://api.deepseek.com/v1",
		APIKey: "sk-test", Model: "deepseek-chat", Persona: "你是待办助手",
		ParamsJSON: `{"temperature":0.3}`,
	}
	if err := repo.SaveAIConfig(want); err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	got, err := repo.LoadAIConfig()
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	if got == nil || got.Protocol != want.Protocol || got.BaseURL != want.BaseURL ||
		got.APIKey != want.APIKey || got.Model != want.Model ||
		got.Persona != want.Persona || got.ParamsJSON != want.ParamsJSON || got.UpdatedAt <= 0 {
		t.Fatalf("读回不一致: got=%+v want=%+v", got, want)
	}
	if !got.Ready() {
		t.Fatalf("齐备配置应判 Ready")
	}

	// 覆盖写：全量替换，ParamsJSON 空串补 {}
	want2 := &AIConfig{Protocol: AIProtocolGemini, Model: "gemini-2.0-flash", APIKey: "g-key"}
	if err := repo.SaveAIConfig(want2); err != nil {
		t.Fatalf("覆盖保存失败: %v", err)
	}
	got2, _ := repo.LoadAIConfig()
	if got2 == nil || got2.Protocol != AIProtocolGemini || got2.BaseURL != "" ||
		got2.Persona != "" || got2.ParamsJSON != "{}" {
		t.Fatalf("覆盖后读回不一致: %+v", got2)
	}

	// 半成品配置（缺 key）也要能读回给设置页编辑
	if err := repo.SaveAIConfig(&AIConfig{Protocol: AIProtocolAnthropic}); err != nil {
		t.Fatalf("保存半成品配置失败: %v", err)
	}
	got3, _ := repo.LoadAIConfig()
	if got3 == nil || got3.Protocol != AIProtocolAnthropic || got3.Ready() {
		t.Fatalf("半成品配置应原样读回且不 Ready: %+v", got3)
	}
}

func TestSaveAIConfigValidation(t *testing.T) {
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)

	cases := []struct {
		name string
		cfg  *AIConfig
	}{
		{"nil", nil},
		{"协议非法", &AIConfig{Protocol: "coze"}},
		{"协议空白", &AIConfig{Protocol: "  "}},
		{"URL 非 http", &AIConfig{Protocol: AIProtocolOpenAI, BaseURL: "ftp://x"}},
		{"params 非对象", &AIConfig{Protocol: AIProtocolOpenAI, ParamsJSON: "[1]"}},
		{"params 非 JSON", &AIConfig{Protocol: AIProtocolOpenAI, ParamsJSON: "{bad"}},
	}
	for _, tc := range cases {
		if err := repo.SaveAIConfig(tc.cfg); err == nil {
			t.Fatalf("%s 应报错", tc.name)
		}
	}
	if cfg, _ := repo.LoadAIConfig(); cfg != nil {
		t.Fatalf("校验失败后不应落行，实际 %+v", cfg)
	}
}
