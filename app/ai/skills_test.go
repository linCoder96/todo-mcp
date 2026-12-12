// 技能系统测试：目录读取/禁用清单/注入片段拼装（t.TempDir 假目录，零 IO 副作用）。
package ai

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSkill 落一个技能文件。
func writeSkill(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("写技能文件失败: %v", err)
	}
}

func TestLoadSkills(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "周报风格.md", "汇报只给结论和风险。\n\n第二行")
	writeSkill(t, dir, "b-说明.md", "  \n\t首行前置空白   压平  ")
	writeSkill(t, dir, "ignored.txt", "不是技能")
	if err := os.Mkdir(filepath.Join(dir, "sub.md"), 0o755); err != nil { // 目录伪装 .md
		t.Fatalf("建目录失败: %v", err)
	}

	skills, err := LoadSkills(dir, nil)
	if err != nil {
		t.Fatalf("读技能目录失败: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("应只收 2 个 .md 文件（.txt 与目录忽略）: %+v", skills)
	}
	// 文件名排序
	if skills[0].Name != "b-说明.md" || skills[1].Name != "周报风格.md" {
		t.Fatalf("应按文件名排序: %q %q", skills[0].Name, skills[1].Name)
	}
	if skills[0].Enabled != true || skills[1].Enabled != true {
		t.Fatalf("无禁用清单应全启用")
	}
	if skills[0].Title != "b-说明" {
		t.Fatalf("Title 应去扩展名: %q", skills[0].Title)
	}
	if skills[0].Preview != "首行前置空白 压平" {
		t.Fatalf("Preview 应取首个非空行并压平: %q", skills[0].Preview)
	}
	if !strings.Contains(skills[1].Content, "第二行") || skills[1].Size == 0 || skills[1].ModTime <= 0 {
		t.Fatalf("内容/尺寸/时间不对: %+v", skills[1])
	}
}

func TestLoadSkillsMissingDir(t *testing.T) {
	skills, err := LoadSkills(filepath.Join(t.TempDir(), "不存在"), nil)
	if err != nil || len(skills) != 0 {
		t.Fatalf("目录不存在应返回空切片无错误: %v %+v", err, skills)
	}
}

func TestDisabledRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if len(LoadDisabled(dir)) != 0 {
		t.Fatalf("无 skills.json 应空清单")
	}
	if err := SaveDisabled(dir, map[string]bool{"b.md": true, "a.md": true, "off.md": false}); err != nil {
		t.Fatalf("写禁用清单失败: %v", err)
	}
	got := LoadDisabled(dir)
	if len(got) != 2 || !got["a.md"] || !got["b.md"] || got["off.md"] {
		t.Fatalf("禁用清单回读不对: %+v", got)
	}
	// off=false 不落盘：skills.json 内容应只含启用的两个名字且有序
	data, _ := os.ReadFile(filepath.Join(dir, SkillsFileName))
	if !strings.Contains(string(data), `"a.md"`) || strings.Contains(string(data), "off.md") {
		t.Fatalf("清单应有序且不含 false 项: %s", data)
	}
	// 技能联动：禁用后 Enabled=false，恢复后 true
	writeSkill(t, dir, "b.md", "内容")
	skills, _ := LoadSkills(dir, got)
	if skills[0].Enabled {
		t.Fatalf("b.md 应为禁用态")
	}
	// 损坏的 skills.json = 全启用（不静默关掉用户技能）
	if err := os.WriteFile(filepath.Join(dir, SkillsFileName), []byte("{bad"), 0o644); err != nil {
		t.Fatalf("写坏文件失败: %v", err)
	}
	if disabled := LoadDisabled(dir); len(disabled) != 0 {
		t.Fatalf("损坏清单应按空处理: %+v", disabled)
	}
}

func TestSkillsPrompt(t *testing.T) {
	skills := []Skill{
		{Name: "a.md", Title: "a", Enabled: true, Content: "规则甲"},
		{Name: "b.md", Title: "b", Enabled: false, Content: "不该出现"},
		{Name: "c.md", Title: "c", Enabled: true, Content: strings.Repeat("长", skillMaxChars+100)},
	}
	out := SkillsPrompt(skills)
	for _, want := range []string{"## 用户技能", "### a", "规则甲"} {
		if !strings.Contains(out, want) {
			t.Fatalf("注入片段缺 %q: %q", want, out)
		}
	}
	if strings.Contains(out, "不该出现") {
		t.Fatalf("禁用技能不应注入")
	}
	if !strings.Contains(out, "技能过长已截断") {
		t.Fatalf("超长技能应截断标注")
	}
	if SkillsPrompt(nil) != "" || SkillsPrompt([]Skill{{Name: "a.md", Enabled: false, Content: "x"}}) != "" {
		t.Fatalf("无启用技能应返回空串")
	}
}

func TestSkillsPromptTotalBudget(t *testing.T) {
	skills := make([]Skill, 0, 20)
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("s%d.md", i)
		skills = append(skills, Skill{
			Name: name, Title: name,
			Enabled: true, Content: strings.Repeat("字", skillMaxChars), // 每条顶满
		})
	}
	out := SkillsPrompt(skills)
	if len(out) > skillsTotalMax+200 { // 预算 + 截断标注的余量
		t.Fatalf("技能块超出总预算: %d", len(out))
	}
	if !strings.Contains(out, "技能较多已截断") {
		t.Fatalf("超预算应标注截断")
	}
}
