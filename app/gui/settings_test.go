package gui

// 设置页测试（2026-12-07）：入口按钮、主题三选一（立即生效 + 持久化 +
// 原生外观同步）、MCP 接入页展示。行为断言为主，复用 gui_test.go 的辅助函数。

import (
	"path/filepath"
	"strings"
	"testing"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// TestSettingsEntry：列表页左下角有「设置」按钮，点击进入设置页（外观子页）；
// 首次进入默认「跟随系统」（否则 radio 组无选中项）。
func TestSettingsEntry(t *testing.T) {
	m, repo := newTestModel(t)
	if _, err := repo.Create(store.TaskInput{Title: "设置入口任务"}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	if !shows(driver, "设置") {
		t.Fatal("列表页应显示「设置」入口按钮")
	}
	click(t, driver, "设置")
	if m.themeMode != themeModeSystem {
		t.Fatalf("首次进入设置页默认应跟随系统，实际 %q", m.themeMode)
	}
	if !shows(driver, "外观与 AI 接入") || !shows(driver, "主题") {
		t.Fatalf("设置页应显示标题与外观内容，实际 labels=%v", labelValues(driver))
	}
	assertLayoutClean(t, driver)
}

// TestThemeModeSwitch：主题点选立即生效并落地 app_prefs；重启（同库新 model）
// 后偏好恢复；原生外观（macOS 标题栏/菜单/文件对话框）同步。
func TestThemeModeSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	m, repo := newTestModelAt(t, path)
	driver := open(t, m)
	click(t, driver, "设置")

	click(t, driver, "深色")
	if m.themeMode != themeModeDark || m.theme != gfx.DarkTheme() {
		t.Fatalf("选深色后 mode=%q theme=%+v", m.themeMode, m.theme)
	}
	if !shows(driver, "当前生效： 深色") {
		t.Fatalf("设置页应显示当前生效深色，labels=%v", labelValues(driver))
	}
	if driver.NativeAppearance() != app.AppearanceDark {
		t.Fatalf("深色主题应同步原生外观，实际 %v", driver.NativeAppearance())
	}
	prefs, err := repo.LoadViewPrefs()
	if err != nil || prefs == nil || prefs.ThemeMode != themeModeDark {
		t.Fatalf("主题偏好未落库: %+v err=%v", prefs, err)
	}

	// 模拟重启：同库新 model，深色偏好应恢复并落地。
	m2, _ := newTestModelAt(t, path)
	if m2.themeMode != themeModeDark || m2.theme != gfx.DarkTheme() {
		t.Fatalf("重启后主题未恢复为深色: mode=%q theme=%+v", m2.themeMode, m2.theme)
	}
	if m2.themeNowLabel() != "深色" {
		t.Fatalf("重启后 themeNowLabel=%q", m2.themeNowLabel())
	}

	// 切回「跟随系统」：主题回到浅色、原生外观交还系统、偏好更新。
	click(t, driver, "跟随系统")
	if m.themeMode != themeModeSystem || m.themeNowLabel() != "浅色" {
		t.Fatalf("切回跟随系统：mode=%q now=%q", m.themeMode, m.themeNowLabel())
	}
	if driver.NativeAppearance() != app.AppearanceUnknown {
		t.Fatalf("跟随系统应把原生外观交还系统，实际 %v", driver.NativeAppearance())
	}
	prefs, _ = repo.LoadViewPrefs()
	if prefs == nil || prefs.ThemeMode != themeModeSystem {
		t.Fatalf("跟随系统偏好未落库: %+v", prefs)
	}
}

// TestMAPage：MCP 子页展示可执行文件、配置 JSON、工具一览与接入步骤。
func TestMAPage(t *testing.T) {
	m, _ := newTestModel(t)
	driver := open(t, m)
	click(t, driver, "设置")
	click(t, driver, "MCP")

	if !shows(driver, "MCP 接入") || !shows(driver, "mcpServers") {
		t.Fatalf("MCP 页应显示标题与配置片段，labels=%v", labelValues(driver))
	}
	if !strings.Contains(m.mcpConfigJSON, "--mcp") {
		t.Fatalf("配置 JSON 应含 --mcp 参数: %q", m.mcpConfigJSON)
	}
	if !shows(driver, "接入三步") || !shows(driver, "list_tasks / create_task") {
		t.Fatalf("MCP 页应显示接入步骤与工具示例，labels=%v", labelValues(driver))
	}
	if !shows(driver, "工具（16 个）") {
		t.Fatalf("MCP 页应显示工具总数，labels=%v", labelValues(driver))
	}
	assertLayoutClean(t, driver)
}

// TestThemeAndViewPrefsCoexist：主题偏好与视图偏好同表共存，互不覆盖。
func TestThemeAndViewPrefsCoexist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	m, _ := newTestModelAt(t, path)
	m.sortField = "title"
	m.applyQueryChange()
	m.themeMode = themeModeLight
	m.applyTheme()
	if err := m.repo.SaveViewPrefs(&store.ViewPrefs{
		StatusTab:    m.tab,
		Conds:        m.filterConds,
		SortField:    m.sortField,
		SortDesc:     m.sortDesc,
		GroupBy:      m.groupBy,
		CalendarView: m.calView,
		ThemeMode:    m.themeMode,
	}); err != nil {
		t.Fatal(err)
	}
	m2, _ := newTestModelAt(t, path)
	if m2.themeMode != themeModeLight || m2.sortField != "title" {
		t.Fatalf("偏好互相覆盖: mode=%q sort=%q", m2.themeMode, m2.sortField)
	}
}
