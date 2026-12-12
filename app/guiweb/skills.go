// GUI 内置 AI 的技能 bindings（2026-12-12 技能系统）：设置页列出技能清单、
// 开关、打开技能目录。技能 = skills 数据目录下一个 .md 文件，禁用清单存
// skills.json（纯文件方案，零 schema 变更）；引擎侧注入见 ai.go
// （aiGenerate 经 skillsDir 每回合现读目录）。
package guiweb

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"todo-mcp/app/ai"
)

// AISkillInfo 设置页的技能条目（wire 形状，字段名 = Go 字段名）。
type AISkillInfo struct {
	Name    string // 文件名（含 .md；开关键）
	Title   string // 去扩展名展示名
	Enabled bool
	Size    int64  // 字节
	ModTime int64  // UnixMilli
	Preview string // 首个非空行压平截断
}

// AISkillsResult 技能目录 + 清单。
type AISkillsResult struct {
	Dir    string // 技能目录绝对路径（空 = 技能功能不可用）
	Skills []AISkillInfo
}

// AISkills 技能目录与全部技能（目录不存在 = 空清单，不算错——首用是常态）。
func (s *TaskService) AISkills() (*AISkillsResult, error) {
	res := &AISkillsResult{Dir: s.skillsDir}
	if s.skillsDir == "" {
		return res, nil
	}
	skills, err := ai.LoadSkills(s.skillsDir, ai.LoadDisabled(s.skillsDir))
	if err != nil {
		return nil, err
	}
	for _, sk := range skills {
		res.Skills = append(res.Skills, AISkillInfo{
			Name: sk.Name, Title: sk.Title, Enabled: sk.Enabled,
			Size: sk.Size, ModTime: sk.ModTime, Preview: sk.Preview,
		})
	}
	return res, nil
}

// AISkillToggle 开/关一条技能（持久化到 skills.json 禁用清单）。name 必须
// 是技能目录里真实存在的 .md 文件名（防路径穿越与任意写）。
func (s *TaskService) AISkillToggle(name string, enabled bool) error {
	if s.skillsDir == "" {
		return fmt.Errorf("技能功能不可用")
	}
	if filepath.Base(name) != name || !strings.EqualFold(filepath.Ext(name), ".md") {
		return fmt.Errorf("非法技能文件名: %s", name)
	}
	if _, err := os.Stat(filepath.Join(s.skillsDir, name)); err != nil {
		return fmt.Errorf("技能文件不存在: %s", name)
	}
	disabled := ai.LoadDisabled(s.skillsDir)
	if enabled {
		delete(disabled, name)
	} else {
		disabled[name] = true
	}
	return ai.SaveDisabled(s.skillsDir, disabled)
}

// AISkillsOpenDir 用资源管理器打开技能目录（不存在则先建），返回目录路径。
func (s *TaskService) AISkillsOpenDir() (string, error) {
	if s.skillsDir == "" {
		return "", fmt.Errorf("技能功能不可用")
	}
	if err := os.MkdirAll(s.skillsDir, 0o755); err != nil {
		return "", fmt.Errorf("创建技能目录失败: %w", err)
	}
	if err := exec.Command("explorer", s.skillsDir).Start(); err != nil {
		return "", fmt.Errorf("打开技能目录失败: %w", err)
	}
	return s.skillsDir, nil
}
