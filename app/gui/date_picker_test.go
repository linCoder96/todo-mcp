package gui

// 编辑弹窗内联日期时间面板的无头测试（2026-12-07，第三版）。
//
// 覆盖：面板展开与收起、点日格写回并落库、到期日期+时/分下拉两段选择、
// 「清空」显式置空、打开时按目标字段已有值初始化月份、取消弹窗清理面板状态。
// 面板是编辑弹窗主体里的普通控件（非弹层），这些测试同时回归「Modal 内一切
// 控件可点」的路由口径。

import (
	"testing"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// monthDayText 当前月份 21 号的 yyyy-MM-dd 文本。面板只画本月日格，21 号每月
// 必有，可达名唯一。
func monthDayText() string {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), 21, 0, 0, 0, 0, time.Local).Format(localDateLayout)
}

// scrollEditBody 在编辑弹窗主体的滚动区里滚动（面板在主体下半部，日格与
// 操作行要先滚到可见才能点击）。点取主体中部空白处，滚轮交给内层滚动区。
func scrollEditBody(t *testing.T, driver *app.Driver, deltaY float32) {
	t.Helper()
	if err := driver.Scroll(gfx.ScrollEvent{X: 440, Y: 400, DeltaY: deltaY}); err != nil {
		t.Fatal(err)
	}
}

func TestEditDatePanelPicksStartAndSaves(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "选开始日期"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:选开始日期")

	click(t, driver, "选择开始日期")
	if !m.editDatePanelOpen || m.editDatePanelTarget != dateTargetStart {
		t.Fatalf("面板应展开且目标为开始日期：open=%v target=%q", m.editDatePanelOpen, m.editDatePanelTarget)
	}
	assertLayoutClean(t, driver)
	scrollEditBody(t, driver, 600)
	click(t, driver, "21")

	if want := monthDayText(); m.editStart != want {
		t.Fatalf("点日格应写回开始日期：%q（期望 %q）", m.editStart, want)
	}
	// 点选不收起；同一目标再点按钮收起（按钮在折叠线上方，滚回去再点）
	if !m.editDatePanelOpen {
		t.Fatal("点日格不应收起面板")
	}
	scrollEditBody(t, driver, -600)
	click(t, driver, "选择开始日期")
	if m.editDatePanelOpen {
		t.Fatal("再点选择按钮应收起面板")
	}

	click(t, driver, "保存")
	saved, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.StartAt == nil || time.UnixMilli(*saved.StartAt).In(time.Local).Format(localDateLayout) != monthDayText() {
		t.Fatalf("开始日期未落库：%v", saved.StartAt)
	}
}

func TestEditDatePanelDueDateAndTimeAndSaves(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "选到期时间"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:选到期时间")

	// 先选到日：只选日期时钟点默认 09:00（沿用旧面板口径）
	click(t, driver, "选择到期日期")
	assertLayoutClean(t, driver)
	scrollEditBody(t, driver, 600)
	click(t, driver, "21")
	if want := monthDayText() + " 09:00"; m.editDue != want {
		t.Fatalf("只选到日应默认 09:00：%q（期望 %q）", m.editDue, want)
	}

	// 再经 时/分 下拉改钟点（ui.Select 在 Modal 内可正常弹出）
	click(t, driver, "钟点")
	click(t, driver, "14时")
	if want := monthDayText() + " 14:00"; m.editDue != want {
		t.Fatalf("选时应更新到期时间：%q（期望 %q）", m.editDue, want)
	}
	click(t, driver, "分钟")
	// 分钟下拉首屏从当前值开始只显示一页（0分~16分），选首屏内的 15分
	click(t, driver, "15分")
	if want := monthDayText() + " 14:15"; m.editDue != want {
		t.Fatalf("选分应更新到期时间：%q（期望 %q）", m.editDue, want)
	}

	click(t, driver, "完成")
	if m.editDatePanelOpen {
		t.Fatal("完成应收起面板")
	}
	click(t, driver, "保存")
	saved, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DueAt == nil {
		t.Fatal("到期时间未落库")
	}
	if got := time.UnixMilli(*saved.DueAt).In(time.Local).Format(localTimeLayout); got != monthDayText()+" 14:15" {
		t.Fatalf("到期时间落库值不对：%q", got)
	}
}

func TestEditDatePanelClearsAndCancelCleans(t *testing.T) {
	m, repo := newTestModel(t)
	day := time.Date(2030, 5, 6, 0, 0, 0, 0, time.Local)
	millis := day.UTC().UnixMilli()
	task, err := repo.Create(store.TaskInput{Title: "置空日期", StartAt: &millis})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:置空日期")

	// 打开时按已有开始日期初始化到 2030 年 5 月（月标题是纯文本，用 shows 查）
	click(t, driver, "选择开始日期")
	if !shows(driver, "2030年5月") {
		t.Fatalf("面板应显示已有值的月份（texts: %v）", labelValues(driver))
	}

	// 清空：清目标字段并收起，保存显式置空
	scrollEditBody(t, driver, 600)
	click(t, driver, "清空")
	if m.editStart != "" || m.editDatePanelOpen {
		t.Fatalf("清空应清字段并收起：start=%q open=%v", m.editStart, m.editDatePanelOpen)
	}
	click(t, driver, "保存")
	saved, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.StartAt != nil {
		t.Fatalf("清空保存应显式置空开始日期：%v", saved.StartAt)
	}

	// 取消弹窗应清理面板状态（endEdit → closeDatePanel）
	click(t, driver, "编辑任务:置空日期")
	click(t, driver, "选择开始日期")
	click(t, driver, "取消")
	if m.editDatePanelOpen || m.editDatePanelTarget != "" {
		t.Fatalf("取消编辑应清理面板状态：open=%v target=%q", m.editDatePanelOpen, m.editDatePanelTarget)
	}
}
