// 用户技能（2026-12-12）：自定义提示词包。默认全启用，禁用清单存 skills.json
// （{"disabled": ["<键>"]}）——纯文件方案，零 schema 变更；引擎每回合现读目录，
// 改文件或开关立即生效，无缓存失效问题。
//
// 两种形态（同一目录内可混放）：
//   - 扁平文件：<dir>/<名字>.md 即一条技能（键=文件名，如 "周报.md"）
//   - 目录技能包（2026-12-15）：<dir>/<包名>/SKILL.md 即一条技能（键=目录名，
//     如 "todo-herdr-omp-workflow"）——与 agent 技能包同布局，包内兄弟文件
//     （lead-prompt.md 等）不注入，助手需要时按路径现读。
//
// 有 frontmatter（--- 包裹的 name/description）时：标题取 name、预览取
// description，正文剥离 frontmatter 后再注入（省上下文预算）；无 frontmatter
// 则标题=文件名/目录名、预览=首个非空行、正文=原文。
//
// 纪律同本包：纯标准库、不 import wails、无包级 init 副作用；技能是用户的
// 本地文件，与「人设」同一信任水位（原文注入 system，不做转义）。
package ai

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 技能文件的尺寸约束（保护上下文预算；与 aiToolResultMax 同一量级思路）。
const (
	SkillsFileName = "skills.json"
	SkillIndexName = "SKILL.md" // 目录技能包内的入口文件（agent 技能包约定）
	skillMaxChars  = 8192       // 单技能截断（字节）
	skillsTotalMax = 32768      // 技能块总预算（字节）
	skillPreview   = 120        // 设置页预览（rune）
)

// Skill 一条用户技能（扁平 .md 文件或目录技能包）。
type Skill struct {
	Name    string   // 技能键（开关键）：文件名含 .md，或目录名（目录包）
	Title   string   // 展示名：frontmatter name > 去扩展名文件名 / 目录名
	Content string   // 正文（目录包=SKILL.md；已剥离 frontmatter）
	Preview string   // frontmatter description > 首个非空行；压平截断
	Files   []string // 目录包内的兄弟文件清单（相对包目录；仅目录包非空）
	Dir     string   // 目录包绝对路径（扁平文件为空）；供「按需读兄弟文件」解析
	Size    int64    // SKILL.md / 文件的原始字节
	ModTime int64    // UnixMilli（展示用）
	Enabled bool     // 不在禁用清单即启用
}

// LoadSkills 列出技能目录下的全部技能（扁平 .md 文件 + 含 SKILL.md 的子目录，
// 按键排序），禁用清单之外的都视为启用。目录不存在 = 无技能（不算错——首用
// 是常态）。子目录无 SKILL.md 则跳过（普通目录，非技能包）。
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
		if e.IsDir() {
			// 目录技能包：必须有 SKILL.md，键=目录名
			pkgDir := filepath.Join(dir, e.Name())
			path := filepath.Join(pkgDir, SkillIndexName)
			s, err := loadSkillFile(e.Name(), path, e.Name())
			if err != nil {
				if os.IsNotExist(err) {
					continue // 普通目录，不是技能包
				}
				return nil, fmt.Errorf("读取技能包 %s 失败: %w", e.Name(), err)
			}
			s.Dir = pkgDir
			s.Files = listSiblingFiles(pkgDir)
			out = append(out, s)
			continue
		}
		if !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		title := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		s, err := loadSkillFile(e.Name(), filepath.Join(dir, e.Name()), title)
		if err != nil {
			return nil, fmt.Errorf("读取技能 %s 失败: %w", e.Name(), err)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	// 标注启用态（disabled 之外的都启用）
	for i := range out {
		out[i].Enabled = !disabled[out[i].Name]
	}
	return out, nil
}

// listSiblingFiles 列出技能包内的兄弟文件（不含入口 SKILL.md，含各层子目录内
// 文件，路径相对包目录、斜杠分隔），按路径排序。正文不读——只作「按需读」清单。
func listSiblingFiles(pkgDir string) []string {
	var out []string
	_ = filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(pkgDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == SkillIndexName {
			return nil // 入口文件正文已在 Content 里
		}
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	return out
}

// loadSkillFile 读一条技能条目：读文件 + 解析 frontmatter + 组装 Skill。
// key=技能键（开关键）、path=实际文件、fallbackTitle=无 frontmatter name 时的
// 展示名（扁平文件=去扩展名文件名，目录包=目录名）。
func loadSkillFile(key, path, fallbackTitle string) (Skill, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Skill{}, err
	}
	title, desc, body := parseFrontmatter(string(data))
	if title == "" {
		title = fallbackTitle
	}
	preview := desc
	if preview == "" {
		preview = firstLine(body)
	}
	return Skill{
		Name:    key,
		Title:   title,
		Content: body,
		Preview: preview,
		Size:    info.Size(),
		ModTime: info.ModTime().UnixMilli(),
	}, nil
}

// parseFrontmatter 解析可选的 --- 头部（name/description），返回标题、描述与
// 剥离 frontmatter 后的正文。无合法 frontmatter 时标题/描述为空、正文=原文。
// 只认首行的 `---` 到下一个 `---`（agent 技能包约定），不引 YAML 依赖。
func parseFrontmatter(s string) (title, desc, body string) {
	lines := strings.Split(s, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", "", s
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 { // 未闭合 = 不是 frontmatter，按原文处理
		return "", "", s
	}
	for _, line := range lines[1:end] {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "name:"):
			if title == "" {
				title = unquote(strings.TrimSpace(line[len("name:"):]))
			}
		case strings.HasPrefix(line, "description:"):
			if desc == "" {
				desc = unquote(strings.TrimSpace(line[len("description:"):]))
			}
		}
	}
	body = strings.TrimLeft(strings.Join(lines[end+1:], "\n"), "\n")
	return title, desc, body
}

// unquote 去掉 frontmatter 值两侧的成对引号（"..." 或 '...'）。
func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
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
// 超 skillsTotalMax 停止追加并标注）。目录技能包只内联入口正文 + 兄弟文件
// 清单（绝对路径），兄弟文件正文不注入——助手需要时用 run_command 按路径读，
// 避免每回合把整包塞进上下文。无启用技能返回空串。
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
		part += siblingIndex(s)
		if total+len(part) > skillsTotalMax {
			b.WriteString("\n\n…（技能较多已截断，其余未加载）")
			break
		}
		b.WriteString(part)
		total += len(part)
	}
	return b.String()
}

// siblingIndex 目录技能包的兄弟文件清单片段（绝对路径，供按需读）；扁平文件
// 无兄弟文件返回空串。
func siblingIndex(s Skill) string {
	if len(s.Files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n本技能包含以下文件（未自动展开，需要时用 run_command 按路径读取）：")
	for _, name := range s.Files {
		abs := filepath.Join(s.Dir, filepath.FromSlash(name))
		fmt.Fprintf(&b, "\n- %s", filepath.ToSlash(abs))
	}
	return b.String()
}
