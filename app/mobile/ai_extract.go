// ai_extract.go 实现移动端语音听写的 AI 提取端点（2026-12-28）：
// POST /api/ai-extract {"text":"..."} → {"candidates":[{"title":..,"dueAt":..}]}。
//
// 提取核心（口语提示词、校验、解析）在 app/ai 的 voice_extract.go，与桌面
// guiweb 绑定共用同一实现；本文件只做鉴权后（由 routes 的 auth 包裹）的
// JSON 编解码、ai_config 读取与 provider 装配（薄包装，禁止 import guiweb）。
package mobile

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"todo-mcp/app/ai"
)

// aiNewProviderForVoice provider 构造 seam：仅语音提取路径，测试可替换成
// fake；与桌面 guiweb 的同名 seam 各自独立。
var aiNewProviderForVoice = ai.NewProvider

// aiExtractMaxBody 请求体上限（语音转写文本上限 2000 字，1 MiB 足够宽裕）。
const aiExtractMaxBody = 1 << 20

// aiExtract POST /api/ai-extract：语音转写文本 → 候选任务列表。
func (s *Server) aiExtract(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, aiExtractMaxBody)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	if _, err := ai.ValidateVoiceText(body.Text); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.repo.LoadAIConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cfg == nil || !cfg.Ready() {
		writeErr(w, http.StatusBadRequest, "未配置 AI 模型，请先在桌面设置页配置模型后再试")
		return
	}
	provider, err := aiNewProviderForVoice(ai.ConfigFromStore(cfg))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ai.VoiceExtractTimeout)
	defer cancel()
	cands, err := ai.ExtractVoiceTasks(ctx, provider, body.Text, time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands})
}
