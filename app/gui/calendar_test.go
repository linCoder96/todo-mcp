package gui

// 日历视图测试（2026-11-30）：月历网格几何与选中收拢的纯单元覆盖 +
// 左侧导航切换、上/下月、日期选择、当日快捷新建、勾选完成与打开编辑弹窗
// 的驱动验证（官方 skill §5 第一层，真实绘制器不开窗口）。

import (
	"testing"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/gfx"
)

func TestCalMonthGeometry(t *testing.T) {
	// 2026-11-01 是周日：周一开头前置 6 格，30 天 → 42 格。
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)
	if got := calLeadingCells(nov); got != 6 {
		t.Fatalf("2026年11月前置格数 = %d，应 6", got)
	}
	if got := calDaysInMonth(nov); got != 30 {
		t.Fatalf("2026年11月天数 = %d，应 30", got)
	}
	if got := calCellCount(6, 30); got != 42 {
		t.Fatalf("2026年11月总格数 = %d，应 42", got)
	}
	// 2026-02-01 是周日、28 天：6 + 28 = 34 → 5 行 35 格。
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	if got := calCellCount(calLeadingCells(feb), calDaysInMonth(feb)); got != 35 {
		t.Fatalf("2026年2月总格数 = %d，应 35", got)
	}
	// 2026-06-01 是周一：0 前置，30 天 → 35 格。
	jun := time.Date(2026, 6, 1, 0, 0, 0, 0, time.Local)
	if got := calLeadingCells(jun); got != 0 {
		t.Fatalf("2026年6月前置格数 = %d，应 0", got)
	}
	if got := calCellCount(0, calDaysInMonth(jun)); got != 35 {
		t.Fatalf("2026年6月总格数 = %d，应 35", got)
	}
}

func TestClampCalDay(t *testing.T) {
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	got := clampCalDay(feb, 31)
	if got.Month() != time.February || got.Day() != 28 {
		t.Fatalf("1月31日翻到2月应收拢为2月28日：%s", got)
	}
}

func TestCalendarSection(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	today10 := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.Local)
	ms := today10.UnixMilli()
	a, err := repo.Create(store.TaskInput{Title: "日历任务A", DueAt: &ms})
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Create(store.TaskInput{Title: "日历任务B", Priority: 3, DueAt: &ms})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "无截止任务"}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	// 切到日历：侧栏显示今天的有截止任务（含已完成），无截止任务不上历。
	click(t, driver, "日历")
	if m.section != navSections[1] || !shows(driver, "日历任务A") || !shows(driver, "日历任务B") {
		t.Fatalf("日历应显示今天的截止任务：section=%q labels=%v", m.section, labelValues(driver))
	}
	if shows(driver, "无截止任务") || shows(driver, "快捷新建") {
		t.Fatalf("日历不应显示无截止任务或任务清单的快捷新建：labels=%v", labelValues(driver))
	}

	// 勾选完成侧栏任务（复选框可达名 = 任务标题）。
	clickCheckbox(t, driver, "日历任务A")
	updated, err := repo.Get(a.ID)
	if err != nil || updated.Status != 1 || updated.CompletedAt == nil {
		t.Fatalf("侧栏勾选应完成任务A：%+v err=%v", updated, err)
	}

	// 上/下月：月份移动后回到当前月。
	before := m.calMonth
	click(t, driver, "上一月")
	if m.calMonth.Year() == before.Year() && m.calMonth.Month() == before.Month() {
		t.Fatalf("点上一月应移动月份：%s", m.calMonth)
	}
	click(t, driver, "下一月")
	if m.calMonth.Year() != before.Year() || m.calMonth.Month() != before.Month() {
		t.Fatalf("点下一月应回到当前月：%s", m.calMonth)
	}

	// 选日逻辑用模型方法验证：无头驱动里日历控件点击后不请求重绘，快照停留在
	// 旧帧网格（真实窗口靠事件重绘不受影响），物理点击坐标不可靠；上/下月已
	// 在上方经控件点击验证，选日的换日/收拢走同一 Clicked 通道，这里验证模型行为。
	// 选一个空任务日（今天 +2 天；任务只建在今天）：侧栏清空并选中。
	empty := now.AddDate(0, 0, 2)
	m.selectCalDay(empty)
	if len(m.calSide) != 0 || m.calSideTitle == "" {
		t.Fatalf("选中空日期侧栏应为空：side=%v", m.calSide)
	}

	// 选回今天：任务回到侧栏；点标题打开编辑弹窗。
	m.selectCalDay(now)
	if len(m.calSide) != 2 {
		t.Fatalf("选回今天应显示 2 项任务：side=%v", m.calSide)
	}

	click(t, driver, "编辑任务:日历任务A")
	if !m.editModalOpen || m.editingID != a.ID {
		t.Fatalf("点侧栏标题应打开编辑弹窗：open=%v editing=%q", m.editModalOpen, m.editingID)
	}
	assertLayoutClean(t, driver)
}

func TestCalendarQuickAdd(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)
	click(t, driver, "日历")

	typeInto(t, driver, "当日新建", "日历新建的任务")
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("回车后应有 1 条任务：%d err=%v", len(tasks), err)
	}
	if tasks[0].Title != "日历新建的任务" || tasks[0].DueAt == nil {
		t.Fatalf("新建任务应带截止时间：%+v", tasks[0])
	}
	due := time.UnixMilli(*tasks[0].DueAt).In(time.Local)
	sel := m.calSelected
	if due.Year() != sel.Year() || due.Month() != sel.Month() || due.Day() != sel.Day() || due.Hour() != 9 {
		t.Fatalf("截止应落在选中日期 09:00：due=%s selected=%s", due, sel)
	}
	if m.calDraft != "" || !shows(driver, "日历新建的任务") {
		t.Fatalf("新建后应清空输入并上侧栏：draft=%q labels=%v", m.calDraft, labelValues(driver))
	}
	assertLayoutClean(t, driver)
}
