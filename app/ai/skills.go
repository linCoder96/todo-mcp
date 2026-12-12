// 用户技能（2026-12-12）：自定义提示词包——skills 数据目录下一个 .md 文件
// 即一条技能，整篇内容注入 system。默认全启用，禁用清单存 skills.json
// （{"disabled": ["文件名.md"]}）——纯文件方案，零 schema 变更；引擎每回合
// 现读目录，改文件或开关立即生效，无缓存失效问题。
//
// 纪律同本包：纯标准库、不 import wails、无包级 init 副作用；技能是用户的
// 本地文件，与「人设」同一信任水位（原文注入 system，不做转义）。
package ai

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 技能文件的尺寸约束（保护上下文预算；与 aiToolResultMax 同一量级思路）。
const (
	SkillsFileName = "skills.json"
	skillMaxChars  = 8192  // 单技能截断（字节）
	skillsTotalMax = 32768 // 技能块总预算（字节）
	skillPreview   = 120   // 设置页预览（rune）
)

// Skill 一条用户技能（skills 目录下的一个 .md 文件）。
type Skill struct {
	Name    string // 文件名（含 .md；开关键）
	Title   string // 去扩展名的展示名
	Content string // 全文（未截断的原文）
	Preview string // 首个非空行压平后截断（设置页展示）
	Size    int64  // 字节
	ModTime int64  // UnixMilli（展示用）
	Enabled bool   // 不在禁用清单即启用
}

// LoadSkills 列出技能目录下的全部 .md 文件（文件名排序），按禁用清单之外
// 全部视为启用。目录不存在 = 无技能（不算错——首用是常态）。
func LoadSkills(dir string, disabled map[string]bool) ([]Skill, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取技能目录失败: %w", err)
	}
	var out []Skill
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取技能 %s 失败: %w", e.Name(), err)
		}
		info, err := e.Info()
		if err != nil {
			return nil, fmt.Errorf("读取技能 %s 信息失败: %w", e.Name(), err)
		}
		out = append(out, Skill{
			Name:    e.Name(),
			Title:   strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())),
			Content: string(data),
			Preview: firstLine(string(data)),
			Size:    info.Size(),
			ModTime: info.ModTime().UnixMilli(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	// 标注启用态（disabled 之外的都启用）
	for i := range out {
		out[i].Enabled = !disabled[out[i].Name]
	}
	return out, nil
}

// firstLine 首个非空行压平后按 rune 截断（设置页预览）。
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > skillPreview {
			return string(r[:skillPreview]) + "…"
		}
		return line
	}
	return ""
}

// LoadDisabled 读禁用清单：缺失/损坏 = 空清单（全部启用——文件损坏不应
// 静默关掉用户技能，宁可全开）。
func LoadDisabled(dir string) map[string]bool {
	out := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(dir, SkillsFileName))
	if err != nil {
		return out
	}
	var parsed struct {
		Disabled []string `json:"disabled"`
	}
	if json.Unmarshal(data, &parsed) != nil {
		return out
	}
	for _, name := range parsed.Disabled {
		out[name] = true
	}
	return out
}

// SaveDisabled 原子写回禁用清单（tmp + rename，写一半不丢旧清单）。
func SaveDisabled(dir string, disabled map[string]bool) error {
	names := make([]string, 0, len(disabled))
	for name, on := range disabled {
		if on {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	data, err := json.MarshalIndent(map[string]any{"disabled": names}, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, SkillsFileName+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("写技能开关失败: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, SkillsFileName)); err != nil {
		return fmt.Errorf("提交技能开关失败: %w", err)
	}
	return nil
}

// SkillsPrompt 启用技能 → system 注入片段（每条截断 skillMaxChars，总量
// 超 skillsTotalMax 停止追加并标注）。无启用技能返回空串。
func SkillsPrompt(skills []Skill) string {
	var enabled []Skill
	for _, s := range skills {
		if s.Enabled {
			enabled = append(enabled, s)
		}
	}
	if len(enabled) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## 用户技能\n\n以下是用户在技能文件里自定义的补充指令，结合工具与任务上下文自觉遵循：")
	total := 0
	for _, s := range enabled {
		content := s.Content
		if len(content) > skillMaxChars {
			content = content[:skillMaxChars] + "\n…（技能过长已截断）"
		}
		part := fmt.Sprintf("\n\n### %s\n%s", s.Title, content)
		if total+len(part) > skillsTotalMax {
			b.WriteString("\n\n…（技能较多已截断，其余未加载）")
			break
		}
		b.WriteString(part)
		total += len(part)
	}
	return b.String()
}
