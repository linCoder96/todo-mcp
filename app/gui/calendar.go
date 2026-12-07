package gui

// 日历视图（2026-12-04 多视图，任务「日历视图支持多维度视图…」）：
//   - 日 / 周 / 月三档视图（工具栏 ui.Tabs，档位写入 ViewPrefs 持久化）；
//   - 任务按 [开始日期, 结束日期] 闭区间上历（开始晚于结束时按交换后的区间），
//     当天完成的任务额外出现在完成日；完成日与区间同日只出现一次；
//   - 月格直接列出当天任务：按格高自适应最多 3~5 条，超出「+N 更多」；
//     点日期格/「+N」切到日视图；点任务块打开编辑弹窗；
//   - 数据按可见日期范围查询（store.ListCalendarRange），不再套用 200 条分页
//     上限；refresh 时算好每天的 calTasks 下标，绘制只读缓存。
//
// 月/周/日视图全部用页面元素自绘（行/列 + Hit），不用 ui/calendar 组件：
// 组件单元格固定小格、没有承载任务块的画布。

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 日历视图档位（写入 ViewPrefs.CalendarView）。
const (
	calViewDay   = "day"
	calViewWeek  = "week"
	calViewMonth = "month"
)

// calViews 是工具栏切换顺序（截图惯例：日 周 月）。
var calViews = []string{calViewDay, calViewWeek, calViewMonth}

// calViewLabel 是视图档位的展示文案。
func calViewLabel(view string) string {
	switch view {
	case calViewDay:
		return "日"
	case calViewWeek:
		return "周"
	default:
		return "月"
	}
}

// calWeekdays 月历表头：周一开头（国内惯例）。calWeekdayNames 是日期完整
// 可达名用的全称，下标 = time.Weekday()（周日=0）。
var calWeekdays = [7]string{"一", "二", "三", "四", "五", "六", "日"}

var calWeekdayNames = [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

// calDateKey 本地日期分桶键。
func calDateKey(date time.Time) string {
	return date.Format("2006-01-02")
}

// firstOfMonth date 所在月 1 号（本地时区零点）。
func firstOfMonth(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.Local)
}

// calDaysInMonth first 所在月的天数（次月 0 号 = 本月最后一天）。
func calDaysInMonth(first time.Time) int {
	return time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.Local).Day()
}

// calLeadingCells 1 号前的格数（周一开头：周日 → 6，周一 → 0）。
func calLeadingCells(first time.Time) int {
	return (int(first.Weekday()) + 6) % 7
}

// calCellCount 网格总格数：整周，35 或 42 格。
func calCellCount(offset, days int) int {
	return ((offset + days + 6) / 7) * 7
}

// clampCalDay 把日号收拢进 first 所在月（如 1月31日 → 2月28日）。
func clampCalDay(first time.Time, day int) time.Time {
	last := calDaysInMonth(first)
	if day > last {
		day = last
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.Local)
}

// sameCalDate 是否同一本地日期。
func sameCalDate(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// calLocalDay 把 epoch 毫秒归一为本地日期零点。
func calLocalDay(millis int64) time.Time {
	t := time.UnixMilli(millis).In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// calWeekStart date 所在周的周一（本地零点）。
func calWeekStart(date time.Time) time.Time {
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.Local)
	return day.AddDate(0, 0, -calLeadingCells(day))
}

// calTaskSpan 任务在日历上的日期区间（闭区间）。开始晚于结束时交换两端，
// 保证倒填日期的任务不从日历消失；两端都没有返回 ok=false。
func calTaskSpan(task *store.Task) (first, last time.Time, ok bool) {
	switch {
	case task.StartAt != nil && task.DueAt != nil:
		first, last = calLocalDay(*task.StartAt), calLocalDay(*task.DueAt)
	case task.StartAt != nil:
		first, last = calLocalDay(*task.StartAt), calLocalDay(*task.StartAt)
	case task.DueAt != nil:
		first, last = calLocalDay(*task.DueAt), calLocalDay(*task.DueAt)
	default:
		return time.Time{}, time.Time{}, false
	}
	if last.Before(first) {
		first, last = last, first
	}
	return first, last, true
}

// calTaskDueKey 按截止时刻排序的键：无截止用开始日，两者都无排最后。
func calTaskDueKey(task *store.Task) int64 {
	switch {
	case task.DueAt != nil:
		return *task.DueAt
	case task.StartAt != nil:
		return *task.StartAt
	default:
		return math.MaxInt64
	}
}

// calVisibleDays 当前视图的可见日期（本地零点，按时间升序）：
// 月 = 含前后补齐格的整月网格；周 = 周一~周日；日 = 当天。
func (m *model) calVisibleDays() []time.Time {
	switch m.calView {
	case calViewWeek:
		first := calWeekStart(m.calSelected)
		days := make([]time.Time, 7)
		for i := range days {
			days[i] = first.AddDate(0, 0, i)
		}
		return days
	case calViewDay:
		return []time.Time{m.calSelected}
	}
	offset := calLeadingCells(m.calMonth)
	cells := calCellCount(offset, calDaysInMonth(m.calMonth))
	days := make([]time.Time, cells)
	for i := range days {
		days[i] = m.calMonth.AddDate(0, 0, i-offset)
	}
	return days
}

// refreshCalendar 按当前视图的可见范围重查日历数据并重建每日任务桶
// （refresh 末尾与换视图/翻页/选日时调用；失败只记 calError，不影响任务清单）。
func (m *model) refreshCalendar() {
	days := m.calVisibleDays()
	if len(days) == 0 {
		return
	}
	from := days[0]
	to := days[len(days)-1].AddDate(0, 0, 1)
	tasks, err := m.repo.ListCalendarRange(from.UnixMilli(), to.UnixMilli())
	if err != nil {
		m.calError = "日历加载失败：" + err.Error()
		return
	}
	m.calError = ""
	m.calDays = days
	m.calTasks = tasks

	index := make(map[string]int, len(days))
	for i, day := range days {
		index[calDateKey(day)] = i
	}
	m.calDayTasks = make([][]int, len(days))
	for taskIndex, task := range tasks {
		if first, last, ok := calTaskSpan(task); ok {
			for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
				if i, hit := index[calDateKey(day)]; hit {
					m.calDayTasks[i] = appendUniqueTask(m.calDayTasks[i], taskIndex)
				}
			}
		}
		// 完成日额外上历（当天完成的任务，无论区间是否覆盖）。
		if task.CompletedAt != nil {
			if i, hit := index[calDateKey(calLocalDay(*task.CompletedAt))]; hit {
				m.calDayTasks[i] = appendUniqueTask(m.calDayTasks[i], taskIndex)
			}
		}
	}
	for i := range m.calDayTasks {
		list := m.calDayTasks[i]
		slices.SortStableFunc(list, func(a, b int) int {
			ta, tb := m.calTasks[a], m.calTasks[b]
			return cmp.Or(
				cmp.Compare(calTaskDueKey(ta), calTaskDueKey(tb)),
				strings.Compare(ta.Title, tb.Title),
				strings.Compare(ta.ID, tb.ID),
			)
		})
	}

	m.calDayNums = m.calDayNums[:0]
	m.calDayA11y = m.calDayA11y[:0]
	m.calDayHints = m.calDayHints[:0]
	for i, day := range days {
		m.calDayNums = append(m.calDayNums, strconv.Itoa(day.Day()))
		m.calDayA11y = append(m.calDayA11y, fmt.Sprintf("%d年%d月%d日 %s",
			day.Year(), int(day.Month()), day.Day(), calWeekdayNames[int(day.Weekday())]))
		if count := len(m.calDayTasks[i]); count > 0 {
			m.calDayHints = append(m.calDayHints, fmt.Sprintf("%d 项任务", count))
		} else {
			m.calDayHints = append(m.calDayHints, "")
		}
	}
	m.calTitle = m.calTitleForView(days)
}

// appendUniqueTask 追加任务下标；完成日与区间同日时不重复。
func appendUniqueTask(list []int, taskIndex int) []int {
	for _, existing := range list {
		if existing == taskIndex {
			return list
		}
	}
	return append(list, taskIndex)
}

// calTitleForView 工具栏标题：月「2026年11月」、周「2026年11月16日–22日」、
// 日「2026年11月18日 星期三」。
func (m *model) calTitleForView(days []time.Time) string {
	switch m.calView {
	case calViewDay:
		day := days[0]
		return fmt.Sprintf("%d年%d月%d日 %s",
			day.Year(), int(day.Month()), day.Day(), calWeekdayNames[int(day.Weekday())])
	case calViewWeek:
		first, last := days[0], days[len(days)-1]
		switch {
		case first.Year() != last.Year():
			return fmt.Sprintf("%d年%d月%d日–%d年%d月%d日",
				first.Year(), int(first.Month()), first.Day(), last.Year(), int(last.Month()), last.Day())
		case first.Month() != last.Month():
			return fmt.Sprintf("%d年%d月%d日–%d月%d日",
				first.Year(), int(first.Month()), first.Day(), int(last.Month()), last.Day())
		default:
			return fmt.Sprintf("%d年%d月%d日–%d日",
				first.Year(), int(first.Month()), first.Day(), last.Day())
		}
	}
	return fmt.Sprintf("%d年%d月", m.calMonth.Year(), int(m.calMonth.Month()))
}

// calShift 上/下一档：月 ±1 月、周 ±7 天、日 ±1 天；选中日跟随并重查。
func (m *model) calShift(delta int) {
	switch m.calView {
	case calViewDay:
		m.calSelected = m.calSelected.AddDate(0, 0, delta)
	case calViewWeek:
		m.calSelected = m.calSelected.AddDate(0, 0, 7*delta)
	default:
		first := firstOfMonth(m.calMonth.AddDate(0, delta, 0))
		m.calMonth = first
		m.calSelected = clampCalDay(first, m.calSelected.Day())
	}
	m.calMonth = firstOfMonth(m.calSelected)
	m.refreshCalendar()
}

// calToday 回到今天（保持当前视图档位）。
func (m *model) calToday() {
	now := time.Now()
	m.calSelected = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	m.calMonth = firstOfMonth(m.calSelected)
	m.refreshCalendar()
}

// calViewChanged 视图档位切换后（ui.Tabs 已写入 m.calView）：写偏好并重查。
func (m *model) calViewChanged() {
	switch m.calView {
	case calViewDay, calViewWeek, calViewMonth:
	default:
		m.calView = calViewMonth
	}
	m.calMonth = firstOfMonth(m.calSelected)
	m.saveViewPrefs()
	m.refreshCalendar()
}

// calOpenDay 选中某天并切到日视图（月格/周列头/「+N 更多」的点击目标）。
func (m *model) calOpenDay(date time.Time) {
	m.calSelected = date
	m.calMonth = firstOfMonth(date)
	m.calView = calViewDay
	m.saveViewPrefs()
	m.refreshCalendar()
}

// calPrevLabel / calNextLabel 是翻页按钮文案，随视图档位变化。
func (m *model) calPrevLabel() string {
	switch m.calView {
	case calViewDay:
		return "上一天"
	case calViewWeek:
		return "上一周"
	default:
		return "上一月"
	}
}

func (m *model) calNextLabel() string {
	switch m.calView {
	case calViewDay:
		return "下一天"
	case calViewWeek:
		return "下一周"
	default:
		return "下一月"
	}
}

// calMonthCellMinHeight 是月格最小高度：日号 19 + 间距 2 + 3 行任务块
// （各 18 高、行距 2）+ 上下内边距 8 ≈ 87，取 88 保证 chipLimit 下限 3 时
// 三行任务块放得下，不会画进下一行。窗口更矮时由月视图外层 Scroll 兜底。
const calMonthCellMinHeight float32 = 88

// calMonthCellHeight 月格高度：页面可用高度减去工具栏/页边距/星期行后的等分。
// 估算而非精确布局值——只用于决定每格放几条任务，宁小勿大以免文字被裁切。
func (m *model) calMonthCellHeight(c ui.C, rows int) float32 {
	const chrome float32 = 132 // 工具栏 + 页边距 + 星期行 + 行距估算
	available := c.Bounds().Height - chrome
	if available < 0 {
		available = 0
	}
	cell := available/float32(rows) - 4
	if cell < calMonthCellMinHeight {
		cell = calMonthCellMinHeight
	}
	return cell
}

// calMonthChipLimit 按格高决定每格最多放几行：3~5 条（任务块 18 高、间距 2）。
func calMonthChipLimit(cell float32) int {
	limit := int((cell - 26) / 20)
	if limit < 3 {
		limit = 3
	}
	if limit > 5 {
		limit = 5
	}
	return limit
}

// calendarPage 日历页：工具栏（标题/翻页/今天/视图切换）+ 当前视图。
func (m *model) calendarPage(c ui.C) {
	theme := c.Theme()
	ui.Column(c).Fill().Pad(16).Gap(12).Children(func() {
		m.calToolbar(c)
		// errorText 是 apply 的统一错误落点（任务清单页同源），日历页同样显示。
		if m.calError != "" {
			ui.Text(c, m.calError).Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
		}
		if m.errorText != "" {
			ui.Text(c, m.errorText).Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
		}
		switch m.calView {
		case calViewWeek:
			m.calWeekView(c)
		case calViewDay:
			m.calDayView(c)
		default:
			m.calMonthView(c)
		}
	})
}

// calToolbar 标题 + 翻页 + 今天 + 日/周/月切换。
func (m *model) calToolbar(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, m.calTitle).FontSize(20).Weight(gfx.WeightSemibold)
		ui.Text(c, "任务按开始~结束日期上历").FontSize(theme.Metrics.FontSizeS).Muted()
		ui.Spacer(c)
		if ui.Button(c, m.calPrevLabel()).Small().Ghost().Clicked() {
			m.calShift(-1)
		}
		if ui.Button(c, "今天").Small().Clicked() {
			m.calToday()
		}
		if ui.Button(c, m.calNextLabel()).Small().Ghost().Clicked() {
			m.calShift(1)
		}
		if ui.Tabs(c, &m.calView, calViews, calViewLabel).Changed() {
			m.calViewChanged()
		}
	})
}

// calMonthView 全宽月格：7 列 × 5/6 行，行高等分；每格列当天任务。
func (m *model) calMonthView(c ui.C) {
	theme := c.Theme()
	rows := len(m.calDays) / 7
	if rows == 0 {
		return
	}
	cellHeight := m.calMonthCellHeight(c, rows)
	chipLimit := calMonthChipLimit(cellHeight)
	ui.Column(c).FillWidth().Grow(1).Children(func() {
		// 星期头固定；窗口过矮或 6 行月份时网格在下方滚动，而不是越出页面。
		ui.Row(c).FillWidth().Gap(4).Children(func() {
			for _, name := range calWeekdays {
				ui.Row(c).Basis(0).Grow(1).Items(ui.Center).Children(func() {
					ui.Text(c, name).FontSize(theme.Metrics.FontSizeS).Muted()
				})
			}
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for row := range rows {
					ui.Row(c).FillWidth().Height(cellHeight).Gap(4).Children(func() {
						for col := range 7 {
							m.calMonthDayCell(c, row*7+col, chipLimit)
						}
					})
				}
			})
		})
	})
}

// calMonthDayCell 一个日期格：日号 + 至多 chipLimit 行任务（含「+N 更多」）。
// 点格空白处切日视图；点任务块打开编辑；点「+N」切日视图。
func (m *model) calMonthDayCell(c ui.C, index, chipLimit int) {
	theme := c.Theme()
	date := m.calDays[index]
	selected := sameCalDate(date, m.calSelected)
	today := sameCalDate(date, time.Now())
	outside := date.Month() != m.calMonth.Month()
	id := ui.ID(c)
	// Clip：格子尺寸固定，任务再多也只在本格内排（配合 chipLimit 与「+N 更多」），
	// 任何内容都不许画出格边界盖住相邻日期。
	cell := ui.Column(c).Basis(0).Grow(1).FillHeight().Pad(4).Gap(2).Radius(6).
		Background(theme.Card).Border(1, theme.Border).Clip()
	if selected {
		cell.Background(theme.Selection)
	} else if outside {
		cell.Opacity(0.6)
	}
	// 悬停用描边而非底色：选中（蓝底）/今天等底色不被盖掉。
	cell.Hover(ui.Look{}.Border(theme.Ring))
	cell.HitWith(id, m.calDayA11y[index], gfx.HitOptions{Cursor: gfx.PointerCursorHand}).Children(func() {
		num := ui.Text(c, m.calDayNums[index]).FontSize(12).Weight(gfx.WeightMedium)
		if today {
			num.Color(theme.Primary)
		}
		items := m.calDayTasks[index]
		shown := chipLimit
		if len(items) > chipLimit {
			shown = chipLimit - 1 // 留一行给「+N 更多」
		}
		// 任务块区自带滚动兜底：格高估算有偏差时在格内滚动，绝不再画进下一行。
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for k := range min(shown, len(items)) {
					m.calMonthChip(c, m.calTasks[items[k]])
				}
				if rest := len(items) - shown; rest > 0 {
					more := ui.Text(c, fmt.Sprintf("+%d 更多", rest)).FontSize(11).Muted()
					if more.Hit(ui.ID(c), "查看 "+m.calDayA11y[index]+" 全部任务").Clicked() {
						// 切视图会改变本次绘制正在渲染的日期列表，推迟到绘制结束后
						//（c.After 只在点击事件过程里生效），避免旧网格继续按下标取新切片。
						c.After(func() { m.calOpenDay(date) })
					}
				}
			})
		})
	})
	if cell.Clicked() {
		c.After(func() { m.calOpenDay(date) })
	}
}

// calMonthChip 月格里的一个任务块：单行标题（超长省略），完成态淡化，逾期红字；
// 悬停加深底色。块的宽度被格子约束，标题用 Grow(1) 撑满剩余宽度才能让 Ellipsis
// 真正截断——不给宽度的长标题会按内容宽度撑开整块并压到相邻日期格上。
func (m *model) calMonthChip(c ui.C, task *store.Task) {
	theme := c.Theme()
	done := task.Status == 1
	overdue := task.Status == 0 && task.DueAt != nil && *task.DueAt < time.Now().UnixMilli()
	id := ui.ID(c)
	chip := ui.Row(c).FillWidth().Height(18).PadSides(0, 4, 0, 4).Radius(4).
		Background(theme.Muted).Clip()
	if done {
		chip.Opacity(0.55)
	}
	chip.Hover(ui.Look{}.Background(theme.Hover))
	chip.HitWith(id, "编辑任务:"+task.Title, gfx.HitOptions{Cursor: gfx.PointerCursorHand}).Children(func() {
		text := ui.Text(c, task.Title).Grow(1).Ellipsis().FontSize(11)
		if overdue {
			text.Color(theme.Danger)
		}
	})
	if chip.Clicked() {
		m.beginEdit(task)
	}
}

// calWeekView 周视图：7 列（周一~周日），每列当天任务卡片，列内滚动。
func (m *model) calWeekView(c ui.C) {
	ui.Row(c).Grow(1).FillWidth().Gap(8).Children(func() {
		for i := range m.calDays {
			m.calWeekColumn(c, i)
		}
	})
}

// calWeekColumn 周视图的一列：列头（点=进日视图）+ 可滚动的任务卡片。
func (m *model) calWeekColumn(c ui.C, index int) {
	theme := c.Theme()
	date := m.calDays[index]
	today := sameCalDate(date, time.Now())
	selected := sameCalDate(date, m.calSelected)
	headerID := ui.ID(c)
	ui.Column(c).Basis(0).Grow(1).FillHeight().Border(1, theme.Border).Radius(6).Children(func() {
		header := ui.Row(c).FillWidth().Pad(6).Gap(6).Items(ui.Center).Background(theme.Card)
		if selected {
			header.Background(theme.Selection)
		}
		// 列宽严格 1/7，一行放不下「周几+日号+今天+计数」，分两行：第一行日期、
		// 第二行任务计数（超长省略）。
		header.Hit(headerID, m.calDayA11y[index]).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
					ui.Text(c, calWeekdays[(int(date.Weekday())+6)%7]).FontSize(12).Weight(gfx.WeightMedium)
					ui.Text(c, m.calDayNums[index]).FontSize(12)
					if today {
						ui.Text(c, "今天").FontSize(10).Color(theme.Primary)
					}
				})
				if hint := m.calDayHints[index]; hint != "" {
					ui.Text(c, hint).FontSize(10).Muted().Ellipsis()
				}
			})
		})
		if header.Clicked() {
			c.After(func() { m.calOpenDay(date) })
		}
		ui.Scroll(c).Grow(1).FillWidth().Pad(4).Children(func() {
			items := m.calDayTasks[index]
			if len(items) == 0 {
				ui.Text(c, "—").FontSize(11).Muted()
				return
			}
			for _, taskIndex := range items {
				m.calWeekCard(c, m.calTasks[taskIndex])
			}
		})
	})
}

// calWeekCard 周视图里的任务卡片：标题 + 截止时刻；点=打开编辑弹窗。
func (m *model) calWeekCard(c ui.C, task *store.Task) {
	theme := c.Theme()
	done := task.Status == 1
	overdue := task.Status == 0 && task.DueAt != nil && *task.DueAt < time.Now().UnixMilli()
	id := ui.ID(c)
	card := ui.Column(c).FillWidth().Gap(1).Pad(4).Radius(4).Background(theme.Muted).Clip()
	if done {
		card.Opacity(0.55)
	}
	card.Hover(ui.Look{}.Background(theme.Hover))
	card.HitWith(id, "编辑任务:"+task.Title, gfx.HitOptions{Cursor: gfx.PointerCursorHand}).Children(func() {
		title := ui.Text(c, task.Title).Ellipsis().FontSize(11)
		if overdue {
			title.Color(theme.Danger)
		}
		if task.DueAt != nil {
			ui.Text(c, time.UnixMilli(*task.DueAt).In(time.Local).Format("15:04")).
				FontSize(10).Muted()
		}
	})
	if card.Clicked() {
		m.beginEdit(task)
	}
}

// calDayView 日视图：当日任务完整列表（勾选=完成，点标题=编辑）+ 快捷新建。
func (m *model) calDayView(c ui.C) {
	theme := c.Theme()
	var items []int
	if len(m.calDayTasks) > 0 {
		items = m.calDayTasks[0]
	}
	ui.Column(c).Grow(1).FillWidth().Children(func() {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("%d 项任务", len(items))).
				FontSize(theme.Metrics.FontSizeS).Muted()
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if ui.TextField(c, &m.calDraft, "当日新建", "在选中日期新建任务，回车即建").Grow(1).Submitted() {
				m.addCalTask()
			}
			if ui.Button(c, "添加").Small().Clicked() {
				m.addCalTask()
			}
		})
		if len(items) == 0 {
			ui.Text(c, "当日没有任务").Muted()
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for _, taskIndex := range items {
					m.calDayRow(c, m.calTasks[taskIndex])
				}
			})
		})
	})
}

// calDayRow 日视图的一行：复选框（完成/取消）+ 标题 + 优先级 + 截止时刻。
func (m *model) calDayRow(c ui.C, task *store.Task) {
	theme := c.Theme()
	overdue := task.Status == 0 && task.DueAt != nil && *task.DueAt < time.Now().UnixMilli()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		checked := task.Status == 1
		// 复选框只画方框，任务标题作可达名（与任务清单完成列同口径）
		if ui.Checkbox(c, &checked, "").Label(task.Title).Changed() {
			m.toggleComplete(task, checked)
		}
		title := ui.Text(c, task.Title).Grow(1).Ellipsis()
		if task.Status == 1 {
			title.Muted()
		}
		if title.Hit(ui.ID(c), "编辑任务:"+task.Title).Clicked() {
			m.beginEdit(task)
		}
		if task.Priority > 0 {
			m.priorityBadge(c, task.Priority)
		}
		if task.DueAt != nil {
			due := ui.Text(c, time.UnixMilli(*task.DueAt).In(time.Local).Format("15:04")).FontSize(12)
			if overdue {
				due.Color(theme.Danger)
			} else {
				due.Muted()
			}
		}
	})
}

// addCalTask 日视图快捷新建：截止取选中日期 09:00（日历新建只有日期语义，
// 之后可在编辑弹窗改）。标题非空即创建。
func (m *model) addCalTask() {
	title := strings.TrimSpace(m.calDraft)
	if title == "" {
		return
	}
	due := time.Date(m.calSelected.Year(), m.calSelected.Month(), m.calSelected.Day(), 9, 0, 0, 0, time.Local)
	ms := due.UnixMilli()
	m.apply(func() error {
		_, err := m.repo.Create(store.TaskInput{Title: title, DueAt: &ms})
		if err == nil {
			m.calDraft = ""
		}
		return err
	})
}
