package gui

// 编辑弹窗日期时间面板（日期/时间输入框 + 快捷按钮）的无头测试（2026-12-07）。

import (
	"testing"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/gfx"
)

func TestDatePanelEditsStart(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "面板开始"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:面板开始")
	click(t, driver, "选择开始日期")
	assertLayoutClean(t, driver)
	if !m.datePanelOpen || m.datePanelTarget != dateTargetStart {
		t.Fatalf("面板应打开且目标为开始日期：open=%v target=%q", m.datePanelOpen, m.datePanelTarget)
	}
	if m.pickerDate != time.Now().Format(localDateLayout) {
		t.Fatalf("空值应回退今天：%q", m.pickerDate)
	}

	click(t, driver, "日期")
	if err := driver.Key(gfx.KeyEnd, 0); err != nil {
		t.Fatal(err)
	}
	for range len("2026-12-07") {
		if err := driver.Key(gfx.KeyBackspace, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := driver.Type("2025-12-15"); err != nil {
		t.Fatal(err)
	}
	if m.editStart != "2025-12-15" {
		t.Fatalf("输入日期应写回开始日期：%q", m.editStart)
	}

	click(t, driver, "完成")
	if m.datePanelOpen {
		t.Fatal("完成应关闭面板")
	}
	click(t, driver, "保存")
	saved, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.StartAt == nil {
		t.Fatal("开始日期未落库")
	}
	if got := time.UnixMilli(*saved.StartAt).In(time.Local).Format(localDateLayout); got != "2025-12-15" {
		t.Fatalf("落库日期错误：%q", got)
	}
}

func TestDatePanelEditsDue(t *testing.T) {
	m, repo := newTestModel(t)
	due := time.Date(2026, 12, 20, 9, 30, 0, 0, time.Local).UnixMilli()
	if _, err := repo.Create(store.TaskInput{Title: "面板到期", DueAt: &due}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:面板到期")
	click(t, driver, "选择到期日期")
	assertLayoutClean(t, driver)
	if m.datePanelTarget != dateTargetDue {
		t.Fatalf("目标应为到期时间：%q", m.datePanelTarget)
	}
	if m.pickerDate != "2026-12-20" || m.pickerTime != "09:30" {
		t.Fatalf("应回填原到期时间：%q %q", m.pickerDate, m.pickerTime)
	}

	click(t, driver, "现在")
	if m.editDue == "2026-12-20 09:30" {
		t.Fatalf("现在应填入当前时间：%q", m.editDue)
	}
	if _, err := time.ParseInLocation(localTimeLayout, m.editDue, time.Local); err != nil {
		t.Fatalf("现在后格式应可解析：%q %v", m.editDue, err)
	}

	click(t, driver, "清空")
	if m.editDue != "" {
		t.Fatalf("清空应清掉到期时间：%q", m.editDue)
	}
	if m.datePanelOpen {
		t.Fatal("清空后应收起面板")
	}
}

func TestDatePanelSwitchTargetAndCancel(t *testing.T) {
	m, repo := newTestModel(t)
	if _, err := repo.Create(store.TaskInput{Title: "面板切换"}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:面板切换")
	// 面板打开时点击外部只会关闭面板，所以先完成再打开另一个目标。
	click(t, driver, "选择开始日期")
	if m.datePanelTarget != dateTargetStart {
		t.Fatalf("首次打开应指向开始日期：%q", m.datePanelTarget)
	}
	click(t, driver, "完成")
	click(t, driver, "选择到期日期")
	if !m.datePanelOpen || m.datePanelTarget != dateTargetDue {
		t.Fatalf("再次打开应指向到期时间：open=%v target=%q", m.datePanelOpen, m.datePanelTarget)
	}
	click(t, driver, "完成")
	click(t, driver, "取消")
	if m.datePanelOpen || m.datePanelTarget != "" {
		t.Fatalf("关闭编辑弹窗应清理面板状态：open=%v target=%q", m.datePanelOpen, m.datePanelTarget)
	}
}
