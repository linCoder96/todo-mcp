package gui

// 日历视图（2026-11-30，任务「新增日历视图」）：左侧导航新增「日历」页签。
// 月历用 viva 自带 ui/calendar（应用自持月份快照，框架不推导日期），
// 侧栏列出选中日期的截止任务。数据口径与仪表盘一致：全部未归档任务
//（含已完成），按截止时间的本地日期分桶；数据在 refresh 时算好，
// 绘制只读缓存、零分配。

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/calendar"
)

// calWeekdays 月历表头：周一开头（国内惯例）。calWeekdayNames 是日期完整
// 可达名用的全称，下标 = time.Weekday()（周日=0）。
var calWeekdays = [7]string{"一", "二", "三", "四", "五", "六", "日"}

var calWeekdayNames = [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

// calSideItem 侧栏的一个任务条目：展示文本重建时算好，绘制零分配。
type calSideItem struct {
	task     *store.Task
	rowKey   int    // 行键（stableRowKey，同任务清单口径）
	done     bool   // 已完成（勾选态）
	dueLabel string // 截止时刻 HH:mm
	overdue  bool   // 进行中且截止时刻已过（侧栏红字）
}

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

// calCellDate 第 i 格（网格位置）对应的日期。
func (m *model) calCellDate(i int) time.Time {
	return m.calMonth.AddDate(0, 0, i-calLeadingCells(m.calMonth))
}

// refreshCalendar 重查日历数据（refresh 末尾调用；失败只记 calError，
// 不影响任务清单与仪表盘）。已完成任务同样上历（勾选态在侧栏可见）。
func (m *model) refreshCalendar() {
	tasks, err := m.repo.List(store.TaskFilter{}, 1000, 0)
	if err != nil {
		m.calError = "日历加载失败：" + err.Error()
		return
	}
	m.calError = ""
	m.calTasks = m.calTasks[:0]
	for _, task := range tasks {
		if task.DueAt != nil {
			m.calTasks = append(m.calTasks, task)
		}
	}
	// 同日内按截止时刻先后排列；同截止按 ID 决胜（List 在任务被更新后顺序
	// 会变，决胜保证侧栏顺序跨刷新稳定）。
	slices.SortStableFunc(m.calTasks, func(a, b *store.Task) int {
		return cmp.Or(cmp.Compare(*a.DueAt, *b.DueAt), strings.Compare(a.ID, b.ID))
	})
	clear(m.calByDay)
	for i, task := range m.calTasks {
		key := calDateKey(time.UnixMilli(*task.DueAt).In(time.Local))
		m.calByDay[key] = append(m.calByDay[key], i)
	}
	m.calDirty = true
	m.rebuildCalSide()
}

// rebuildCalSide 重建选中日期的侧栏条目与标题计数（选中换日/数据重查时调用）。
func (m *model) rebuildCalSide() {
	now := time.Now().UnixMilli()
	indexes := m.calByDay[calDateKey(m.calSelected)]
	side := make([]calSideItem, 0, len(indexes))
	for _, index := range indexes {
		task := m.calTasks[index]
		side = append(side, calSideItem{
			task:     task,
			rowKey:   stableRowKey(task.ID),
			done:     task.Status == 1,
			overdue:  task.Status == 0 && *task.DueAt < now,
			dueLabel: time.UnixMilli(*task.DueAt).In(time.Local).Format("15:04"),
		})
	}
	m.calSide = side
	m.calSideTitle = fmt.Sprintf("%d月%d日 %s",
		int(m.calSelected.Month()), m.calSelected.Day(), calWeekdayNames[int(m.calSelected.Weekday())])
	m.calSideCount = fmt.Sprintf("%d 项", len(side))
}

// shiftCalMonth 上/下一月（±1）；选中日收拢到新月的同号日（31日 → 2月28日）。
func (m *model) shiftCalMonth(delta int) {
	first := firstOfMonth(m.calMonth.AddDate(0, delta, 0))
	m.calMonth = first
	m.calSelected = clampCalDay(first, m.calSelected.Day())
	m.rebuildCalSide()
}

// selectCalDay 选中某天（点日期格）；点相邻月日期时顺带翻到该月。
func (m *model) selectCalDay(date time.Time) {
	m.calSelected = date
	if date.Year() != m.calMonth.Year() || date.Month() != m.calMonth.Month() {
		m.calMonth = firstOfMonth(date)
	}
	m.rebuildCalSide()
}

// addCalTask 侧栏当日快捷新建：标题非空即创建，截止取选中日期 09:00
// （日历新建只有日期语义，给一个白天默认时刻，之后可在编辑弹窗改）。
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

// prepareCalendar 月快照缓存：月份没变且数据没重查时不重建（绘制零分配）。
func (m *model) prepareCalendar() {
	key := m.calMonth.Year()*12 + int(m.calMonth.Month())
	if key != m.calKey || m.calDirty {
		m.calKey, m.calDirty = key, false
		m.rebuildCalSnapshot()
	}
}

// rebuildCalSnapshot 换月/重查时重建文本缓存：标题、日号、完整可达名与
// 格上任务计数提示（可达性 Hint）。
func (m *model) rebuildCalSnapshot() {
	m.calTitle = fmt.Sprintf("%d年%d月", m.calMonth.Year(), int(m.calMonth.Month()))
	offset := calLeadingCells(m.calMonth)
	cells := calCellCount(offset, calDaysInMonth(m.calMonth))
	for i := range cells {
		date := m.calMonth.AddDate(0, 0, i-offset)
		m.calNums[i] = strconv.Itoa(date.Day())
		m.calA11y[i] = fmt.Sprintf("%d年%d月%d日 %s",
			date.Year(), int(date.Month()), date.Day(), calWeekdayNames[int(date.Weekday())])
		if count := len(m.calByDay[calDateKey(date)]); count > 0 {
			m.calHints[i] = fmt.Sprintf("%d 项任务", count)
		} else {
			m.calHints[i] = ""
		}
	}
}

// fillCalOptions 每次绘制填充月快照：写复用缓冲，不分配。
func (m *model) fillCalOptions() {
	today := time.Now()
	offset := calLeadingCells(m.calMonth)
	cells := calCellCount(offset, calDaysInMonth(m.calMonth))
	for i := range cells {
		date := m.calCellDate(i)
		cell := &m.calCells[i]
		cell.ID = m.calDayIDs[i]
		cell.Label = m.calNums[i]
		cell.AccessibilityLabel = m.calA11y[i]
		cell.Hint = m.calHints[i]
		cell.Value = ""
		cell.Selected = sameCalDate(date, m.calSelected)
		cell.Today = sameCalDate(date, today)
		cell.Outside = date.Month() != m.calMonth.Month()
		cell.Disabled = false
		cell.RangeStart, cell.RangeMiddle, cell.RangeEnd = false, false, false
	}
	m.calCal.Options.MonthTitle = m.calTitle
	m.calCal.Options.Weekdays = calWeekdays
	m.calCal.Options.Days = m.calCells[:cells]
}

// calendarPage 日历页：月历（上/下月与日期格点击就地处理）+ 选中日期任务侧栏。
func (m *model) calendarPage(c ui.C) {
	theme := c.Theme()
	m.prepareCalendar()
	ui.Column(c).Fill().Pad(16).Gap(12).Children(func() {
		ui.Row(c).Gap(12).Items(ui.Center).Children(func() {
			ui.Text(c, "日历").FontSize(20).Weight(gfx.WeightSemibold)
			ui.Text(c, "按截止时间查看任务").FontSize(theme.Metrics.FontSizeS).Muted()
		})
		// errorText 是 apply 的统一错误落点（任务清单页同源），日历页同样显示。
		if m.calError != "" {
			ui.Text(c, m.calError).Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
		}
		if m.errorText != "" {
			ui.Text(c, m.errorText).Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
		}
		ui.Row(c).Grow(1).Gap(24).Children(func() {
			// 左：月历。ui.Control 无固有大小，须显式尺寸；高按 6 行网格预留，
			// 换月不跳动。月份快照在 View 前填充，点击在 View 后读（官方用法）。
			ui.Column(c).Width(360).Children(func() {
				m.fillCalOptions()
				calendar.View(c, "月历", &m.calCal).Size(352, 336)
				if m.calCal.Clicked(m.calPrev) {
					m.shiftCalMonth(-1)
				} else if m.calCal.Clicked(m.calNext) {
					m.shiftCalMonth(1)
				} else {
					for i := range m.calCal.Options.Days {
						if m.calCal.Clicked(m.calDayIDs[i]) {
							m.selectCalDay(m.calCellDate(i))
							break
						}
					}
				}
			})
			m.calSidePanel(c)
		})
	})
}

// calSidePanel 选中日期的任务侧栏：日期标题 + 当日快捷新建 + 任务列表
// （勾选=完成/取消，点标题=打开编辑弹窗）。
func (m *model) calSidePanel(c ui.C) {
	theme := c.Theme()
	ui.Column(c).Grow(1).Fill().Children(func() {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, m.calSideTitle).Weight(gfx.WeightSemibold)
			ui.Text(c, m.calSideCount).FontSize(theme.Metrics.FontSizeS).Muted()
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if ui.TextField(c, &m.calDraft, "当日新建", "在选中日期新建任务，回车即建").Grow(1).Submitted() {
				m.addCalTask()
			}
			if ui.Button(c, "添加").Small().Clicked() {
				m.addCalTask()
			}
		})
		if len(m.calSide) == 0 {
			ui.Text(c, "当日没有任务").Muted()
			return
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			// 快照迭代：行内点击会触发 apply→refresh→rebuildCalSide 重建
			// m.calSide，直接 range 模型字段会让本次绘制混读新旧两代切片
			//（键重复 panic）。本次绘制自洽渲染旧数据，下一帧自动刷新。
			side := m.calSide
			for i := range side {
				item := &side[i]
				ui.Row(c.KeyInt(item.rowKey)).Gap(8).Items(ui.Center).Children(func() {
					checked := item.done
					// 复选框只画方框，任务标题作可达名（与任务清单完成列同口径）
					if ui.Checkbox(c, &checked, "").Label(item.task.Title).Changed() {
						m.toggleComplete(item.task, checked)
					}
					title := ui.Text(c, item.task.Title).Grow(1).Ellipsis()
					if item.done {
						title.Muted()
					}
					if title.Hit(ui.ID(c), "编辑任务:"+item.task.Title).Clicked() {
						m.beginEdit(item.task)
					}
					if item.task.Priority > 0 {
						m.priorityBadge(c, item.task.Priority)
					}
					due := ui.Text(c, item.dueLabel).FontSize(12)
					if item.overdue {
						due.Color(theme.Danger)
					} else {
						due.Muted()
					}
				})
			}
		})
	})
}
