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
	if err := os.Mkdir(filepath.Join(dir, "sub.md"), 0o755); err != nil { // 目录伪装 .md 且无 SKILL.md
		t.Fatalf("建目录失败: %v", err)
	}

	skills, err := LoadSkills(dir, nil)
	if err != nil {
		t.Fatalf("读技能目录失败: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("应只收 2 个 .md 文件（.txt 与无 SKILL.md 的目录忽略）: %+v", skills)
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

// TestLoadSkillsDirPackages 目录技能包：<dir>/<包名>/SKILL.md 即一条技能，
// 键=目录名，frontmatter 的 name/description 作标题/预览，正文剥离 frontmatter；
// 与扁平文件混放，按 key 排序；无 SKILL.md 的目录跳过。
func TestLoadSkillsDirPackages(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "扁平技能.md", "扁平正文")
	// 目录包：有 frontmatter
	pkg := filepath.Join(dir, "herdr-workflow")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatalf("建技能包目录失败: %v", err)
	}
	skillM := "---\nname: herdr-workflow\ndescription: 用 herdr 调度 omp 干活\n---\n\n# 标题\n\n正文甲\n"
	writeSkill(t, pkg, "SKILL.md", skillM)
	writeSkill(t, pkg, "lead-prompt.md", "兄弟文件不该被读作技能")
	// 无 frontmatter 的目录包
	pkg2 := filepath.Join(dir, "aaa-plain")
	if err := os.Mkdir(pkg2, 0o755); err != nil {
		t.Fatalf("建技能包目录失败: %v", err)
	}
	writeSkill(t, pkg2, "SKILL.md", "\n\n无头部正文")
	// 普通目录（无 SKILL.md）应被跳过
	if err := os.Mkdir(filepath.Join(dir, "普通目录"), 0o755); err != nil {
		t.Fatalf("建普通目录失败: %v", err)
	}

	skills, err := LoadSkills(dir, nil)
	if err != nil {
		t.Fatalf("读技能目录失败: %v", err)
	}
	if len(skills) != 3 {
		t.Fatalf("应得 1 扁平 + 2 目录包 = 3: %+v", skills)
	}
	// key 排序：aaa-plain < herdr-workflow < 扁平技能.md（ASCII < 中文）
	if skills[0].Name != "aaa-plain" || skills[1].Name != "herdr-workflow" || skills[2].Name != "扁平技能.md" {
		t.Fatalf("应按 key 排序: %q %q %q", skills[0].Name, skills[1].Name, skills[2].Name)
	}
	// 目录包带 frontmatter：Title=name、Preview=description、正文剥头部
	if skills[1].Title != "herdr-workflow" || skills[1].Preview != "用 herdr 调度 omp 干活" {
		t.Fatalf("frontmatter 未生效: %+v", skills[1])
	}
	if strings.Contains(skills[1].Content, "name:") || strings.Contains(skills[1].Content, "---") {
		t.Fatalf("正文应剥离 frontmatter: %q", skills[1].Content)
	}
	if !strings.Contains(skills[1].Content, "正文甲") {
		t.Fatalf("正文应保留主体: %q", skills[1].Content)
	}
	// 兄弟文件不被当作技能（否则会多出一条 lead-prompt.md）
	for _, sk := range skills {
		if strings.Contains(sk.Name, "lead-prompt") {
			t.Fatalf("技能包兄弟文件不应成为独立技能: %+v", sk)
		}
	}
	// 无 frontmatter 的目录包：Title 回退目录名，Preview 取首个非空行
	if skills[0].Title != "aaa-plain" || skills[0].Preview != "无头部正文" {
		t.Fatalf("无头部目录包回退不对: %+v", skills[0])
	}
	// 兄弟文件清单：目录包采集（不含入口 SKILL.md），扁平文件为空
	if skills[1].Dir == "" || len(skills[1].Files) != 1 || skills[1].Files[0] != "lead-prompt.md" {
		t.Fatalf("目录包兄弟文件清单不对: dir=%q files=%v", skills[1].Dir, skills[1].Files)
	}
	if skills[2].Dir != "" || len(skills[2].Files) != 0 {
		t.Fatalf("扁平文件不应有兄弟文件清单: dir=%q files=%v", skills[2].Dir, skills[2].Files)
	}
}

// TestSkillsPromptSiblingIndex 目录技能包：system 注入只含入口正文 + 兄弟文件
// 清单（绝对路径），兄弟文件正文不注入。
func TestSkillsPromptSiblingIndex(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "pkg")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatalf("建包失败: %v", err)
	}
	writeSkill(t, pkg, "SKILL.md", "入口正文")
	writeSkill(t, pkg, "lead-prompt.md", "兄弟文件正文甲乙丙")

	skills, err := LoadSkills(dir, nil)
	if err != nil || len(skills) != 1 {
		t.Fatalf("应得 1 个技能包: %v %+v", err, skills)
	}
	out := SkillsPrompt(skills)
	if !strings.Contains(out, "入口正文") {
		t.Fatalf("应注入入口正文: %q", out)
	}
	if strings.Contains(out, "兄弟文件正文甲乙丙") {
		t.Fatalf("兄弟文件正文不应注入: %q", out)
	}
	// 清单里应出现兄弟文件的绝对路径（斜杠归一）
	wantPath := filepath.ToSlash(filepath.Join(pkg, "lead-prompt.md"))
	if !strings.Contains(out, wantPath) {
		t.Fatalf("清单应含兄弟文件绝对路径 %q: %q", wantPath, out)
	}
	if !strings.Contains(out, "按路径读取") {
		t.Fatalf("清单应说明按需读取: %q", out)
	}

	// 扁平文件：无兄弟清单
	flat := []Skill{{Name: "a.md", Title: "a", Enabled: true, Content: "扁平"}}
	if outFlat := SkillsPrompt(flat); strings.Contains(outFlat, "本技能包含以下文件") {
		t.Fatalf("扁平文件不应有兄弟清单: %q", outFlat)
	}
}

// TestParseFrontmatter 头部解析边界：未闭合 / 非首行 / 引号值 / 无头部。
func TestParseFrontmatter(t *testing.T) {
	cases := []struct {
		in                  string
		wantTitle, wantDesc string
		wantBody            string
	}{
		{"---\nname: x\ndescription: 描述\n---\n正文", "x", "描述", "正文"},
		{"---\nname: \"带引号\"\ndescription: '单引'\n---\nB", "带引号", "单引", "B"},
		{"---\nname: x\n---\n\n\n正文", "x", "", "正文"},
		{"无头部\n正文", "", "", "无头部\n正文"},
		{"---\nname: x\n未闭合", "", "", "---\nname: x\n未闭合"},
		{"正文\n---\nname: x\n---", "", "", "正文\n---\nname: x\n---"},
	}
	for _, c := range cases {
		title, desc, body := parseFrontmatter(c.in)
		if title != c.wantTitle || desc != c.wantDesc || body != c.wantBody {
			t.Fatalf("parseFrontmatter(%q) = (%q,%q,%q)，期望 (%q,%q,%q)",
				c.in, title, desc, body, c.wantTitle, c.wantDesc, c.wantBody)
		}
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
