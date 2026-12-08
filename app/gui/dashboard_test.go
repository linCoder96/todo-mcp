package gui

// 仪表盘测试：统计维度的纯单元覆盖 + 左侧导航切换与图表的驱动验证。

import (
	"encoding/json"
	"testing"

	"todo-mcp/app/store"
)

func TestCountByDimension(t *testing.T) {
	done := 1
	dueA, dueB := int64(1000), int64(9999999999999)
	tasks := []*store.Task{
		{Title: "A", Priority: 3, Status: 0, DueAt: &dueA},
		{Title: "B", Priority: 2, Status: 0, DueAt: &dueB},
		{Title: "C", Priority: 0, Status: done},
	}

	status := countByDimension(tasks, dimStatus, nil)
	if len(status) != 2 || status[0].count != 2 || status[1].count != 1 {
		t.Fatalf("状态统计错误：%v", status)
	}
	priority := countByDimension(tasks, dimPriority, nil)
	if priority[3].label != "高" || priority[3].count != 1 || priority[0].count != 1 {
		t.Fatalf("优先级统计错误：%v", priority)
	}
	due := countByDimension(tasks, dimDue, nil)
	if due[1].count != 1 || due[3].count != 1 || due[4].count != 1 {
		t.Fatalf("到期统计错误：%v", due)
	}
}

func TestCountByCustomField(t *testing.T) {
	// 真实字段的 ID 是 UUID、值以字段名为键（store dto.go 口径）；ID 与键必须
	// 不同，否则测不出 countByField 用错键的回归（2026-12-07 修复的缺陷正是
	// 被旧夹具 ID==键 掩盖的）。
	field := &store.Field{ID: "01a250e3-5718-7328-8835-c2dcc026efe9", Name: "分类", Type: store.FieldTypeSingleSelect}
	tasks := []*store.Task{
		{Title: "A", Values: map[string]json.RawMessage{"分类": json.RawMessage(`"工作"`)}},
		{Title: "B", Values: map[string]json.RawMessage{"分类": json.RawMessage(`"工作"`)}},
		{Title: "C", Values: map[string]json.RawMessage{"分类": json.RawMessage(`"生活"`)}},
		{Title: "D"},
	}
	buckets := countByDimension(tasks, field.ID, []*store.Field{field})
	if len(buckets) != 2 || buckets[0].label != "工作" || buckets[0].count != 2 || buckets[1].count != 1 {
		t.Fatalf("字段统计错误：%v", buckets)
	}
}

// TestDashboardCustomFieldDimension 经真实 store（字段 UUID ID + 按名存值）驱动
// 仪表盘选自定义字段维度：回归「选了维度却恒为空、误显示暂无任务数据」。
func TestDashboardCustomFieldDimension(t *testing.T) {
	m, repo := newTestModel(t)
	field, err := repo.CreateField(store.FieldInput{
		Name: "分类", Type: store.FieldTypeSingleSelect, Display: store.DisplayPlain,
		Options: []string{"工作", "生活"},
	})
	if err != nil {
		t.Fatal(err)
	}
	setValue := func(id, value string) {
		t.Helper()
		values := map[string]json.RawMessage{field.Name: json.RawMessage(`"` + value + `"`)}
		if _, err := repo.Update(id, store.TaskPatch{Values: new(&values)}); err != nil {
			t.Fatal(err)
		}
	}
	taskA, err := repo.Create(store.TaskInput{Title: "维度甲"})
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := repo.Create(store.TaskInput{Title: "维度乙"})
	if err != nil {
		t.Fatal(err)
	}
	taskC, err := repo.Create(store.TaskInput{Title: "维度丙"})
	if err != nil {
		t.Fatal(err)
	}
	setValue(taskA.ID, "工作")
	setValue(taskB.ID, "工作")
	setValue(taskC.ID, "生活")
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	click(t, driver, "仪表盘")
	// 维度下拉有可达名（expect named 口径），选项按字段名展示
	click(t, driver, "统计维度")
	click(t, driver, "分类")
	if m.dashDimension != field.ID {
		t.Fatalf("应选中自定义字段维度：%q", m.dashDimension)
	}
	if m.dashTotal != 3 {
		t.Fatalf("自定义字段维度应统计到 3 项（恒为 0 = 键用错回归）：%d", m.dashTotal)
	}
	if len(m.dashChart.Chart.Values) == 0 {
		t.Fatal("图表应有数据序列")
	}
	countOf := func(label string) int {
		for i, name := range m.dashLabels {
			if name == label && i < len(m.dashChart.Chart.Values[0]) {
				return int(m.dashChart.Chart.Values[0][i])
			}
		}
		return -1
	}
	if got := countOf("工作"); got != 2 {
		t.Fatalf("「工作」应计 2：%d（labels=%v values=%v）", got, m.dashLabels, m.dashChart.Chart.Values[0])
	}
	if got := countOf("生活"); got != 1 {
		t.Fatalf("「生活」应计 1：%d（labels=%v values=%v）", got, m.dashLabels, m.dashChart.Chart.Values[0])
	}
	click(t, driver, "任务清单")
	assertLayoutClean(t, driver)
}

func TestDashboardSectionSwitch(t *testing.T) {
	m, repo := newTestModel(t)
	if _, err := repo.Create(store.TaskInput{Title: "统计任务A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "统计任务B", Priority: 3}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	// 初始在任务清单：左侧页签存在，任务列表正常。
	if m.section != navSections[0] || !shows(driver, "统计任务A") || !shows(driver, "新建") {
		t.Fatalf("初始应在任务清单：section=%q labels=%v", m.section, labelValues(driver))
	}

	click(t, driver, "仪表盘")
	if m.section != navSections[2] || !shows(driver, "统计维度") || !shows(driver, "共统计 2 项") {
		t.Fatalf("仪表盘应显示统计入口与总数：section=%q labels=%v", m.section, labelValues(driver))
	}
	if shows(driver, "新建") {
		t.Fatalf("仪表盘不应显示任务清单的快捷新建：labels=%v", labelValues(driver))
	}

	// 切回任务清单，原功能完整保留。
	click(t, driver, "任务清单")
	if m.section != navSections[0] || !shows(driver, "统计任务B") || !shows(driver, "新建") {
		t.Fatalf("切回任务清单应恢复原界面：section=%q labels=%v", m.section, labelValues(driver))
	}
	assertLayoutClean(t, driver)
}

// TestDashboardCountsAllTasks：仪表盘要的是「全部未归档任务」——曾经的 store 级
// 200 钳制让统计在 200 条处失真（2026-12-08 修复的回归闸）。
func TestDashboardCountsAllTasks(t *testing.T) {
	m, repo := newTestModel(t)
	for range 205 {
		if _, err := repo.Create(store.TaskInput{Title: "统计批量"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if m.dashTotal != 205 {
		t.Fatalf("仪表盘应统计全部 205 项，得到 %d——200 截断回归？", m.dashTotal)
	}
}
