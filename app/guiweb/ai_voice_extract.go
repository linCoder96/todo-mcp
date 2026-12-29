// ai_voice_extract.go 实现「语音听写转写文本 → 候选任务」的 Wails 绑定
// （2026-12-28）。提取语义（口语提示词、校验、解析）全部在 app/ai 的
// voice_extract.go，本文件只做配置读取 + provider 装配 + DTO 转换，与聊天
// 记录提取（ai_extract.go）完全独立，互不共享提示词。
package guiweb

import (
	"context"
	"errors"
	"time"

	"todo-mcp/app/ai"
)

// AIExtractVoiceTasks 把语音识别转写文本交给配置的模型，提取候选任务列表。
// 未配置模型 / 输入为空 / 超长直接报错；模型或解析失败报可读错误由前端
// 降级本地规则解析。
func (s *TaskService) AIExtractVoiceTasks(text string) ([]*ChatImportCandidateDTO, error) {
	if _, err := ai.ValidateVoiceText(text); err != nil {
		return nil, err
	}
	cfg, err := s.repo.LoadAIConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil || !cfg.Ready() {
		return nil, errors.New("未配置 AI 模型，请先在设置页配置模型后再提取")
	}
	provider, err := aiNewProviderForExtract(aiProviderConfig(cfg))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), ai.VoiceExtractTimeout)
	defer cancel()
	cands, err := ai.ExtractVoiceTasks(ctx, provider, text, time.Now())
	if err != nil {
		return nil, err
	}
	out := make([]*ChatImportCandidateDTO, 0, len(cands))
	for _, c := range cands {
		out = append(out, &ChatImportCandidateDTO{Title: c.Title, DueAt: c.DueAt})
	}
	return out, nil
}
