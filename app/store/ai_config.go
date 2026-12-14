// GUI 内置 AI 的模型接入配置持久化（2026-12-10，ai_config 单行表，v11 迁移）。
//
// 写入方只有设置页经 TaskService（guiweb），读方是 GUI 侧 AI 引擎；MCP 模式
// 不启动 AI，不读写本表。与 app_prefs 分表的原因见 migrate.go schemaV11 注释
// （app_prefs 由前端 SavePrefs 全量覆盖，两个写入方共用一行会互相覆盖）。
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AI 协议标识（ai_config.protocol 取值，也是 app/ai 适配器的选择键）。
const (
	AIProtocolOpenAI    = "openai"    // OpenAI 兼容 /chat/completions（含 DeepSeek/Ollama 等兼容端点）
	AIProtocolAnthropic = "anthropic" // Anthropic /v1/messages
	AIProtocolGemini    = "gemini"    // Gemini :streamGenerateContent
)

// 联网搜索源标识（ai_config.search_provider 取值，2026-12-12 联网搜索）。
// 空串 = 不启用；bing = 抓取 Bing 中文结果页（免 key 低配）；tavily =
// Tavily 搜索 API（稳定，需 key）。
const (
	AISearchBing   = "bing"
	AISearchTavily = "tavily"
)

// AIConfig 是模型接入配置。允许部分字段为空（设置页可分步保存）；是否
// 「配置完整可用」由调用方判断（Protocol/Model/APIKey 齐备，见 Ready）。
type AIConfig struct {
	Protocol          string
	BaseURL           string // 空 = 用协议默认端点
	APIKey            string
	Model             string
	Persona           string // 个性化 agent 人设（空 = 用内置默认）
	ParamsJSON        string // 预留扩展参数（temperature 等），恒为合法 JSON（空补 {}）
	SearchProvider    string // 联网搜索源（空 = 不启用；AISearch* 之一）
	SearchAPIKey      string // 搜索源 API key（bing 免 key，恒空；tavily 必填）
	RunCommandEnabled bool   // 是否给助手叠加 run_command 工具（v16 默认开）
	UpdatedAt         int64  // 由 store 写入（UnixMilli），调用方无需设置
}

// Ready 报告配置是否齐备到可以发起请求。OpenAI 兼容端点允许空 key
// （Ollama / LM Studio 等本地推理不鉴权），其余协议必须配 key。
func (c *AIConfig) Ready() bool {
	if c == nil || c.Protocol == "" || c.Model == "" {
		return false
	}
	if c.Protocol == AIProtocolOpenAI {
		return true
	}
	return c.APIKey != ""
}

const aiConfigID = 1 // 单行表固定主键

// LoadAIConfig 读取配置；无行返回 nil（视为从未配置过）。行存在即原样返回
// （哪怕字段不全——设置页要能回显半成品继续编辑），其余库错误原样上抛。
func (r *TaskRepo) LoadAIConfig() (*AIConfig, error) {
	var c AIConfig
	var runCmd int
	err := r.db.QueryRow(
		`SELECT protocol, base_url, api_key, model, persona, params_json, search_provider, search_api_key, run_command_enabled, updated_at
		 FROM ai_config WHERE id = ?`, aiConfigID,
	).Scan(&c.Protocol, &c.BaseURL, &c.APIKey, &c.Model, &c.Persona, &c.ParamsJSON,
		&c.SearchProvider, &c.SearchAPIKey, &runCmd, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 AI 配置失败: %w", err)
	}
	c.RunCommandEnabled = runCmd != 0
	if strings.TrimSpace(c.Protocol) == "" {
		return nil, nil
	}
	return &c, nil
}

// SaveAIConfig 全量覆盖写入配置（UPSERT，可重复调用）。校验拒绝程序错误
// （协议非法 / URL 非 http{s} / params 非对象 JSON），不静默修正。
func (r *TaskRepo) SaveAIConfig(c *AIConfig) error {
	if c == nil {
		return fmt.Errorf("AI 配置不能为空")
	}
	c.Protocol = strings.TrimSpace(c.Protocol)
	switch c.Protocol {
	case AIProtocolOpenAI, AIProtocolAnthropic, AIProtocolGemini:
	default:
		return fmt.Errorf("AI 协议必须是 openai / anthropic / gemini 之一")
	}
	c.BaseURL = strings.TrimSpace(c.BaseURL)
	if c.BaseURL != "" && !strings.HasPrefix(c.BaseURL, "http://") && !strings.HasPrefix(c.BaseURL, "https://") {
		return fmt.Errorf("AI 端点地址必须以 http:// 或 https:// 开头")
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Model = strings.TrimSpace(c.Model)
	if len(c.Model) > 200 {
		return fmt.Errorf("模型名不能超过 200 字符")
	}
	if len(c.Persona) > 8000 {
		return fmt.Errorf("人设提示词不能超过 8000 字符")
	}
	params := strings.TrimSpace(c.ParamsJSON)
	if params == "" {
		params = "{}"
	}
	var paramsObj map[string]any
	if err := json.Unmarshal([]byte(params), &paramsObj); err != nil {
		return fmt.Errorf("AI 扩展参数必须是 JSON 对象: %w", err)
	}
	c.ParamsJSON = params

	c.SearchProvider = strings.TrimSpace(c.SearchProvider)
	switch c.SearchProvider {
	case "", AISearchBing, AISearchTavily:
	default:
		return fmt.Errorf("联网搜索源必须是 bing / tavily 之一")
	}
	c.SearchAPIKey = strings.TrimSpace(c.SearchAPIKey)
	if c.SearchProvider == AISearchTavily && c.SearchAPIKey == "" {
		return fmt.Errorf("Tavily 搜索需要填 API key")
	}
	if c.SearchProvider != AISearchTavily {
		c.SearchAPIKey = "" // 只有 tavily 用 key（bing 免 key），清掉残留
	}

	c.UpdatedAt = time.Now().UnixMilli()
	runCmd := 0
	if c.RunCommandEnabled {
		runCmd = 1
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO ai_config (id, protocol, base_url, api_key, model, persona, params_json, search_provider, search_api_key, run_command_enabled, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   protocol = excluded.protocol, base_url = excluded.base_url, api_key = excluded.api_key,
		   model = excluded.model, persona = excluded.persona, params_json = excluded.params_json,
		   search_provider = excluded.search_provider, search_api_key = excluded.search_api_key,
		   run_command_enabled = excluded.run_command_enabled,
		   updated_at = excluded.updated_at`,
		aiConfigID, c.Protocol, c.BaseURL, c.APIKey, c.Model, c.Persona, c.ParamsJSON,
		c.SearchProvider, c.SearchAPIKey, runCmd, c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("保存 AI 配置失败: %w", err)
	}
	return nil
}
