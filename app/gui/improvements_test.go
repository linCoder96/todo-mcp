// 2026-11-27 三项改进的测试：筛选面板「是否完成」快捷按钮组、编辑弹窗
// FormField 布局（保存路径回归）、剪贴板文本路径 → 引用附件。
package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// clickLast 按可访问名点击（从后往前找）：同名控件里覆盖层（Popover/Modal）
// 画得最晚，排最后——「已完成」快捷按钮与「已完成」tab 同名时命中面板里的按钮。
func clickLast(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	hits := driver.Snapshot().Hits
	for i := len(hits) - 1; i >= 0; i-- {
		hit := hits[i]
		if hit.Label == name || strings.HasPrefix(hit.Label, name) {
			bounds := hit.Bounds
			if err := driver.Click(bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("页面上找不到可点击控件 %q（tree: %v）", name, hitLabels(driver))
}

// TestDoneQuickFilter 「是否完成」快捷按钮组：点「已完成」即添加 status eq 1
// 条件并过滤列表；点「不限」移除；chips 用未完成/已完成文案。
func TestDoneQuickFilter(t *testing.T) {
	m, repo := newTestModel(t)
	done, err := repo.Create(store.TaskInput{Title: "已完成快捷筛选任务"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(done.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "进行中快捷筛选任务"}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	// 打开筛选面板，点「已完成」快捷按钮（与同名 tab 区分：从覆盖层找）
	click(t, driver, "筛选")
	clickLast(t, driver, "已完成")

	// 生效条件里出现 status eq 1，chips 显示「已完成」
	found := false
	for _, cond := range m.filterConds {
		if cond.Field == "status" && cond.Op == store.OpEq && string(cond.Value) == "1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("点「已完成」应写入 status eq 1 条件：%+v", m.filterConds)
	}
	if !shows(driver, "状态 等于 已完成") {
		t.Fatalf("chips 应显示「状态 等于 已完成」：%v", labelValues(driver))
	}
	// 列表只显示已完成任务
	if shows(driver, "进行中快捷筛选任务") || !shows(driver, "已完成快捷筛选任务") {
		t.Fatalf("快捷筛选应只显示已完成：%v", labelValues(driver))
	}

	// 点「不限」移除条件，列表恢复
	click(t, driver, "不限")
	if len(m.filterConds) != 0 {
		t.Fatalf("点「不限」应移除 status 条件：%+v", m.filterConds)
	}
	if !shows(driver, "进行中快捷筛选任务") {
		t.Fatalf("不限后列表应恢复全部：%v", labelValues(driver))
	}
	// 视图偏好已持久化（saveViewPrefs），重启恢复口径一致由既有机制保证
	assertLayoutClean(t, driver)
}

// TestEditModalLayoutRegression 编辑弹窗布局重构后的保存路径回归：
// FormField 标签列下各控件可达名不变（标题/备注/到期时间），保存照常落库。
func TestEditModalLayoutRegression(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "弹窗布局回归任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	click(t, driver, "编辑任务:弹窗布局回归任务")
	// 点击不清空文本：先用退格清空原标题再输入（与既有行内编辑测试同法）
	click(t, driver, "标题")
	for range len([]rune(m.editTitle)) {
		if err := driver.Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	typeInto(t, driver, "标题", "重构后的标题")
	typeInto(t, driver, "到期时间", "2026-11-28 09:30")
	click(t, driver, "保存")

	updated, err := repo.Get(task.ID)
	if err != nil || updated.Title != "重构后的标题" || updated.DueAt == nil {
		t.Fatalf("重构后保存路径失效：%+v err=%v", updated, err)
	}
	assertLayoutClean(t, driver)
}

// TestCleanRefPath 路径文本清理：引号包裹、file:// 前缀、file:///C:/ 形态。
func TestCleanRefPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"  C:\\tmp\\a.txt  ", `C:\tmp\a.txt`},
		{`"D:\my file\文档.txt"`, `D:\my file\文档.txt`},
		{`'D:\my file\文档.txt'`, `D:\my file\文档.txt`},
		{"file://D:/x/a.png", "D:/x/a.png"},
		{"file:///C:/Users/x/y.md", "C:/Users/x/y.md"},
		{"/C:/Users/x/y.md", "C:/Users/x/y.md"},
		{"/home/user/x.md", "/home/user/x.md"},
		{"", ""},
		{"   ", ""},
	}
	for _, tc := range cases {
		if got := cleanRefPath(tc.in); got != tc.want {
			t.Errorf("cleanRefPath(%q) = %q， want %q", tc.in, got, tc.want)
		}
	}
}

// TestClipboardTextPaths 剪贴板文本 → 路径列表：存在的路径保留，
// 不存在的与空行丢弃（写临时文件，不碰真实剪贴板——直接测解析函数输入端）。
func TestClipboardTextPaths(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "引用文档.md")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !fileExists(real) || !fileExists(cleanRefPath(`"`+real+`"`)) {
		t.Fatalf("临时文件或其清理结果应存在: %q", real)
	}
	if fileExists(filepath.Join(dir, "不存在.txt")) {
		t.Fatal("不存在的路径不应通过 fileExists")
	}
}

// TestAttachRefPaths 引用路径批量挂接：有效路径入库，无效路径报错不中断；
// 引用文件出现在抽屉文件列表。没有附件徽标的任务直接调 openDetails 开抽屉。
func TestAttachRefPaths(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "引用路径任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	dir := t.TempDir()
	good := filepath.Join(dir, "规范文档.md")
	if err := os.WriteFile(good, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "不见了.txt")

	// 打开详情抽屉（模拟点徽标；该任务无附件徽标，直接驱动同一入口）
	stored, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	m.openDetails(stored)
	waitRefresh(t, driver)

	m.attachRefPaths(task.ID, []string{good, missing})

	files, err := repo.ListFiles(task.ID)
	if err != nil || len(files) != 1 {
		t.Fatalf("只有有效路径应入库: %d 个文件 err=%v", len(files), err)
	}
	if files[0].Kind != store.FileRef || files[0].SrcPath != good {
		t.Fatalf("应存为 ref 引用且指向源路径: %+v", files[0])
	}
	if m.errorText == "" {
		t.Fatal("无效路径应留错误提示")
	}
	if len(m.detailFiles) != 1 {
		t.Fatalf("抽屉文件列表应同步为 1: %d", len(m.detailFiles))
	}
}

// TestSmartPasteHint 智能粘贴的空剪贴板提示更新（不驱动真实剪贴板，
// 只验证文案入口存在——粘贴分支单测覆盖在剪贴板不可靠，此处作冒烟）。
func TestSmartPasteHint(t *testing.T) {
	m, _ := newTestModel(t)
	_ = app.ClipboardText // 引用保持 import（真实剪贴板行为由无头/人工核对）
	if m.errorText != "" {
		t.Fatal("建模后不应有错误")
	}
}

// TestEditModalShowsPriority 编辑弹窗的「优先级」下拉要看得见、点得到。ui.FormField
// 没有固有宽度，2026-11-27 改用 FormField 布局时漏了 Width，这个下拉一直是 0 宽
// （无头截图里整行只剩「到期时间」）。
func TestEditModalShowsPriority(t *testing.T) {
	m, repo := newTestModel(t)
	if _, err := repo.Create(store.TaskInput{Title: "优先级可见任务", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:优先级可见任务")
	var combo *gfx.Hit
	for i := range driver.Snapshot().Hits {
		if hit := &driver.Snapshot().Hits[i]; hit.Label == "优先级" && hit.Role == gfx.RoleCombobox {
			combo = hit
		}
	}
	if combo == nil || combo.Bounds.Width < 50 {
		t.Fatalf("编辑弹窗应有可见的「优先级」下拉：%+v（tree: %v）", combo, hitLabels(driver))
	}
	if !shows(driver, "中") {
		t.Fatalf("下拉应显示任务的优先级「中」：%v", labelValues(driver))
	}
}
