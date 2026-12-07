package gui

// 日历视图测试（2026-12-04 多视图）：月历几何纯单元覆盖 + 驱动验证：
// 月格任务块、开始~结束区间上历、完成日额外上历、+N 更多、日/周/月切换、
// 翻页与今天、日视图快捷新建、编辑弹窗开始日期回填。

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
)

// clickExact 按可达名精确点击。「日」是「日历」的前缀，视图切换必须用精确
// 匹配，否则会点到左侧导航的「日历」。
func clickExact(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label != name {
			continue
		}
		bounds := hit.Bounds
		if err := driver.Click(bounds.X+bounds.Width/2, bounds.Y+bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("页面上找不到控件 %q（tree: %v）", name, hitLabels(driver))
}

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

// TestCalTaskSpan 开始/结束区间的退化与交换规则。
func TestCalTaskSpan(t *testing.T) {
	day := func(d int) *int64 {
		ms := time.Date(2026, 12, d, 0, 0, 0, 0, time.Local).UnixMilli()
		return &ms
	}
	start, due := day(18), day(20)
	first, last, ok := calTaskSpan(&store.Task{StartAt: start, DueAt: due})
	if !ok || !sameCalDate(first, time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local)) ||
		!sameCalDate(last, time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("区间任务应覆盖 18~20 日：%s~%s ok=%v", first, last, ok)
	}
	// 倒填（开始晚于结束）交换两端，不从日历消失。
	first, last, ok = calTaskSpan(&store.Task{StartAt: due, DueAt: start})
	if !ok || !sameCalDate(first, time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local)) ||
		!sameCalDate(last, time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("倒填区间应交换为 18~20 日：%s~%s", first, last)
	}
	// 只填一端：只在该日。
	first, last, _ = calTaskSpan(&store.Task{StartAt: start})
	if !sameCalDate(first, first) || !sameCalDate(first, last) {
		t.Fatalf("只有开始日时区间应为单日：%s~%s", first, last)
	}
	if _, _, ok := calTaskSpan(&store.Task{}); ok {
		t.Fatal("两端都无日期不应上历")
	}
}

// calIndexForDate 可见日期里某天的下标（测试断言用）。
func calIndexForDate(m *model, date time.Time) int {
	for i, day := range m.calDays {
		if sameCalDate(day, date) {
			return i
		}
	}
	return -1
}

// calDayHasTask 某天的任务桶里是否含指定任务。
func calDayHasTask(m *model, date time.Time, taskID string) bool {
	i := calIndexForDate(m, date)
	if i < 0 {
		return false
	}
	for _, index := range m.calDayTasks[i] {
		if m.calTasks[index].ID == taskID {
			return true
		}
	}
	return false
}

// TestCalendarMonthChipsAndViews：月视图任务块、区间任务、完成日、翻页、
// 今天、日/周/月切换与任务块点击打开编辑弹窗。
func TestCalendarMonthChipsAndViews(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	at := func(hour int) *int64 {
		ms := time.Date(today.Year(), today.Month(), today.Day(), hour, 0, 0, 0, time.Local).UnixMilli()
		return &ms
	}
	a, err := repo.Create(store.TaskInput{Title: "任务九点", DueAt: at(9)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := repo.Create(store.TaskInput{Title: "任务十点", Priority: 3, DueAt: at(10)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "无日期任务"}); err != nil {
		t.Fatal(err)
	}
	// 开始昨天、结束明天：区间内每天上历。
	start := today.AddDate(0, 0, -1).UnixMilli()
	due := today.AddDate(0, 0, 1).UnixMilli()
	spanTask, err := repo.Create(store.TaskInput{Title: "跨天任务", StartAt: &start, DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	click(t, driver, "日历")
	if m.calView != calViewMonth {
		t.Fatalf("默认应为月视图：%q", m.calView)
	}
	if !shows(driver, "任务九点") || !shows(driver, "任务十点") || !shows(driver, "跨天任务") {
		t.Fatalf("月格应列出当天任务：%v", labelValues(driver))
	}
	if shows(driver, "无日期任务") {
		t.Fatalf("无日期任务不应上历：%v", labelValues(driver))
	}
	// 区间任务在区间内的每一天都出现。
	for _, offset := range []int{-1, 0, 1} {
		if !calDayHasTask(m, today.AddDate(0, 0, offset), spanTask.ID) {
			t.Fatalf("跨天任务应在 %+d 天出现", offset)
		}
	}

	// 点任务块打开编辑弹窗（弹窗里开始日期已回填）。
	click(t, driver, "编辑任务:任务九点")
	if !m.editModalOpen || m.editingID != a.ID {
		t.Fatalf("点任务块应打开编辑弹窗：open=%v editing=%q", m.editModalOpen, m.editingID)
	}
	click(t, driver, "取消")

	// 翻页：上一月 → 下一月回到当前月。
	before := m.calMonth
	click(t, driver, "上一月")
	if m.calMonth.Year() == before.Year() && m.calMonth.Month() == before.Month() {
		t.Fatalf("点上一月应移动月份：%s", m.calMonth)
	}
	click(t, driver, "下一月")
	if m.calMonth.Year() != before.Year() || m.calMonth.Month() != before.Month() {
		t.Fatalf("点下一月应回到当前月：%s", m.calMonth)
	}

	// 视图切换：周 → 日。
	clickExact(t, driver, "周")
	if m.calView != calViewWeek || len(m.calDays) != 7 {
		t.Fatalf("点「周」应切到周视图：view=%q days=%d", m.calView, len(m.calDays))
	}
	if !shows(driver, "任务九点") {
		t.Fatalf("周视图应列出当天任务：%v", labelValues(driver))
	}
	clickExact(t, driver, "日")
	if m.calView != calViewDay || len(m.calDays) != 1 {
		t.Fatalf("点「日」应切到日视图：view=%q days=%d", m.calView, len(m.calDays))
	}
	if !shows(driver, "任务九点") {
		t.Fatalf("日视图应列出当天任务：%v", labelValues(driver))
	}
	// 点「今天」回到今天并保持日视图。
	m.calSelected = today.AddDate(0, 0, 3)
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	click(t, driver, "今天")
	if !sameCalDate(m.calSelected, today) {
		t.Fatalf("点今天应选中今天：%s", m.calSelected)
	}
	assertLayoutClean(t, driver)
}

// TestCalendarMoreAndDayView：月格超过上限时显示「+N 更多」，点它进日视图
// 看到全部任务；日视图勾选完成写库。
func TestCalendarMoreAndDayView(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	ms := time.Date(today.Year(), today.Month(), today.Day(), 9, 0, 0, 0, time.Local).UnixMilli()
	var first *store.Task
	for i := range 8 {
		task, err := repo.Create(store.TaskInput{Title: "批量任务" + string(rune('A'+i)), DueAt: &ms})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = task
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "日历")

	shown := 0
	for _, hit := range driver.Snapshot().Hits {
		if len(hit.Label) > len("编辑任务:") && hit.Label[:len("编辑任务:")] == "编辑任务:" {
			shown++
		}
	}
	if shown < 2 || shown > 5 {
		t.Fatalf("月格任务块应 3~5 行（含「+N 更多」），只画出 %d 个任务块", shown)
	}
	// 8 条任务必然溢出：点「+N 更多」进日视图。
	found := false
	for _, hit := range hitLabels(driver) {
		if strings.HasPrefix(hit, "查看 ") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("超过上限应显示「+N 更多」：%v", hitLabels(driver))
	}
	click(t, driver, "查看 ")
	if m.calView != calViewDay {
		t.Fatalf("点「+N 更多」应切到日视图：%q", m.calView)
	}
	if !shows(driver, "批量任务H") {
		t.Fatalf("日视图应列出全部 8 条任务：%v", labelValues(driver))
	}

	// 日视图勾选完成（复选框可达名 = 任务标题）。
	clickCheckbox(t, driver, first.Title)
	updated, err := repo.Get(first.ID)
	if err != nil || updated.Status != 1 || updated.CompletedAt == nil {
		t.Fatalf("勾选应完成任务：%+v err=%v", updated, err)
	}
}

// TestCalendarCompletedDayExtra：结束日已过、当天完成的任务在完成日额外上历。
func TestCalendarCompletedDayExtra(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	yesterdayDue := time.Date(today.Year(), today.Month(), today.Day()-1, 9, 0, 0, 0, time.Local).UnixMilli()
	task, err := repo.Create(store.TaskInput{Title: "逾期才完成", DueAt: &yesterdayDue})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(task.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if !calDayHasTask(m, today, task.ID) {
		t.Fatal("完成日应额外上历")
	}
	if !calDayHasTask(m, today.AddDate(0, 0, -1), task.ID) {
		t.Fatal("结束日仍应上历")
	}
}

// TestCalendarQuickAddInDayView：日视图快捷新建（截止取选中日期 09:00）。
func TestCalendarQuickAddInDayView(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)
	click(t, driver, "日历")
	clickExact(t, driver, "日")
	if m.calView != calViewDay {
		t.Fatalf("应切到日视图：%q", m.calView)
	}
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
		t.Fatalf("新建后应清空输入并上日视图：draft=%q labels=%v", m.calDraft, labelValues(driver))
	}
}

// TestEditStartDate：编辑弹窗开始日期回填、保存与非法格式提示。
func TestEditStartDate(t *testing.T) {
	m, repo := newTestModel(t)
	start := time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local).UnixMilli()
	due := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local).UnixMilli()
	task, err := repo.Create(store.TaskInput{Title: "区间任务", StartAt: &start, DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:区间任务")
	if !m.editModalOpen || m.editStart != "2026-12-18" {
		t.Fatalf("开始日期应回填：open=%v start=%q", m.editModalOpen, m.editStart)
	}

	// 非法格式不落库并提示（弹窗保持打开，便于改正）。
	m.editStart = "2026/12/18"
	click(t, driver, "保存")
	if m.errorText == "" || !m.editModalOpen {
		t.Fatalf("非法开始日期应提示且保留弹窗：open=%v err=%q", m.editModalOpen, m.errorText)
	}
	if saved, _ := repo.Get(task.ID); saved == nil || saved.StartAt == nil || *saved.StartAt != start {
		t.Fatalf("非法输入不应写库：%+v", saved)
	}
	click(t, driver, "取消")

	// 合法保存写库。
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	click(t, driver, "编辑任务:区间任务")
	m.editStart = "2026-12-19"
	click(t, driver, "保存")
	saved, err := repo.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.StartAt == nil || calLocalDay(*saved.StartAt) != calLocalDay(time.Date(2026, 12, 19, 0, 0, 0, 0, time.Local).UnixMilli()) {
		t.Fatalf("开始日期未保存：%+v", saved.StartAt)
	}
}

// countChipHits 快照里「编辑任务:」命中的数量（月格任务块 + 日/周卡片）。
func countChipHits(driver *app.Driver) int {
	n := 0
	for _, hit := range driver.Snapshot().Hits {
		if strings.HasPrefix(hit.Label, "编辑任务:") {
			n++
		}
	}
	return n
}

// TestCalendarChipLimitAdaptsToHeight：月格每格任务块数量随窗口高度自适应
// （3~5 行，含「+N 更多」）：窗口变高后同一天露出更多任务块。
func TestCalendarChipLimitAdaptsToHeight(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	ms := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local).UnixMilli()
	for i := range 8 {
		if _, err := repo.Create(store.TaskInput{Title: "高度任务" + strconv.Itoa(i), DueAt: &ms}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "日历")

	short := countChipHits(driver)
	if short < 1 || short > 4 {
		t.Fatalf("640 高窗口每天应有 1~4 个任务块（3~5 行含更多），得到 %d", short)
	}
	if err := driver.Resize(880, 980); err != nil {
		t.Fatal(err)
	}
	tall := countChipHits(driver)
	if tall <= short {
		t.Fatalf("窗口变高应立即多露出任务块：640 高 %d 个，980 高 %d 个", short, tall)
	}
	if tall > 4 {
		t.Fatalf("每格最多 5 行（4 块 +「+N 更多」），得到 %d 个任务块", tall)
	}
	assertLayoutClean(t, driver)
}

// TestCalendarSmallWindowLayout：360 高最小窗口下月格任务块不得压进下一行：
// 格高下限 88 保证 3 行任务块放得下；网格本身在外层 Scroll 里滚动。
// 除帧内越界外，还用 viva 的布局检查兜住重叠/溢出（ellipsis 横向截断不算）。
func TestCalendarSmallWindowLayout(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	ms := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local).UnixMilli()
	for i := range 8 {
		if _, err := repo.Create(store.TaskInput{Title: "窄窗任务" + strconv.Itoa(i), DueAt: &ms}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "日历")
	if err := driver.Resize(880, 360); err != nil {
		t.Fatal(err)
	}
	if err := driver.Pump(); err != nil {
		t.Fatal(err)
	}
	// 360 高时格高必须不低于下限 88：否则 3 行任务块只露出不到两行，
	// 靠格内 Scroll 虽然不越界，但违背「每格 3~5 条」的口径。
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	dayIndex := calIndexForDate(m, today)
	if dayIndex < 0 {
		t.Fatalf("可见网格里没有今天：%v", m.calDays)
	}
	var cell gfx.Rect
	found := false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == m.calDayA11y[dayIndex] {
			cell, found = hit.Bounds, true
			break
		}
	}
	if !found {
		t.Fatalf("找不到今天的格子：%v", hitLabels(driver))
	}
	const minCellForThreeRows float32 = 87 // 内边距 8 + 日号 19 + 间距 2 + 3×18 块 + 2×2 块间距
	if cell.Height < minCellForThreeRows {
		t.Fatalf("360 高下格高 %.1f 低于 3 行任务块所需 %.1f，会压进下一行或需要格内滚动", cell.Height, minCellForThreeRows)
	}
	chips, more := 0, false
	for _, hit := range driver.Snapshot().Hits {
		if hit.Bounds.Y < cell.Y || hit.Bounds.Y+hit.Bounds.Height > cell.Y+cell.Height+1 {
			continue
		}
		if hit.Bounds.X < cell.X || hit.Bounds.X+hit.Bounds.Width > cell.X+cell.Width+1 {
			continue
		}
		if strings.HasPrefix(hit.Label, "编辑任务:") {
			chips++
		}
		if strings.HasPrefix(hit.Label, "查看 ") {
			more = true
		}
	}
	if chips < 2 || !more {
		t.Fatalf("8 条任务应至少露出 2 个任务块 + 「+N 更多」，得到 %d 块 more=%v", chips, more)
	}
	assertLayoutClean(t, driver)
	for _, problem := range headless.CheckLayout(driver.Snapshot()) {
		switch problem.Kind {
		case headless.LayoutOverlap, headless.LayoutSpill, headless.LayoutOffscreen:
			t.Fatalf("布局问题 %s：%q %+v（%s）", problem.Kind, problem.Text, problem.Bounds, problem.Detail)
		}
	}
}

// TestCalendarChipStaysInsideDayCell：超长标题的任务块必须被日期格约束——
// 七列格子等宽（大小固定），块边界落在本格内（Ellipsis 截断），不允许按内容
// 宽撑开压到相邻日期格上。回归：格子没有 Basis(0)+Grow(1) 等分时，长标题块
// 会把所在格子撑宽，整行七列宽窄不一。
func TestCalendarChipStaysInsideDayCell(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	ms := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.Local).UnixMilli()
	const longTitle = "这是一个非常非常长的任务标题用来验证日历单元格内的超长文本必须省略而不是横向撑开溢出去盖住相邻日期格子"
	if _, err := repo.Create(store.TaskInput{Title: longTitle, DueAt: &ms}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "日历")

	dayLabels := make(map[string]bool, len(m.calDayA11y))
	for _, label := range m.calDayA11y {
		dayLabels[label] = true
	}
	var cells []gfx.Hit
	var chip *gfx.Hit
	for i := range driver.Snapshot().Hits {
		hit := &driver.Snapshot().Hits[i]
		if dayLabels[hit.Label] {
			cells = append(cells, *hit)
		}
		if hit.Label == "编辑任务:"+longTitle {
			chip = hit
		}
	}
	if len(cells) != len(m.calDays) || chip == nil {
		t.Fatalf("日期格 %d 个（应 %d）或任务块缺失（tree: %v）", len(cells), len(m.calDays), hitLabels(driver))
	}
	// 大小固定：全部格子等宽等高（1px 容差）。
	first := cells[0].Bounds
	for _, c := range cells[1:] {
		if absf32(c.Bounds.Width-first.Width) > 1 || absf32(c.Bounds.Height-first.Height) > 1 {
			t.Fatalf("日期格大小不一致：首格 %+v，另有 %+v", first, c.Bounds)
		}
	}
	// 块落在某个日期格内。
	inside := false
	for i := range cells {
		c := &cells[i]
		if chip.Bounds.X >= c.Bounds.X-1 && chip.Bounds.X+chip.Bounds.Width <= c.Bounds.X+c.Bounds.Width+1 &&
			chip.Bounds.Y >= c.Bounds.Y-1 && chip.Bounds.Y+chip.Bounds.Height <= c.Bounds.Y+c.Bounds.Height+1 {
			inside = true
			break
		}
	}
	if !inside {
		t.Fatalf("任务块不在任何日期格内：chip=%+v", chip.Bounds)
	}
	assertLayoutClean(t, driver)
}

// absf32 浮点绝对值（断言容差比较用）。
func absf32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
