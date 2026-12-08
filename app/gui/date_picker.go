package gui

// 编辑任务弹窗的日期时间面板（2026-12-07，第三版）：「选择开始日期 / 选择到期
// 日期」按钮在编辑弹窗主体内联展开面板——不是弹层：
//   - 年月导航（上一月 / 下一月）+ 当月日格（只画本月，点选写回目标字段）；
//   - 到期目标另有 时/分 下拉（ui.Select 在 Modal 内可用）；只选到日默认 09:00；
//   - 今天 / 现在（仅到期）/ 清空 / 完成；点日格不收起，完成或清空收起；
//   - 手输保留：文本框仍可直接输 yyyy-MM-dd / yyyy-MM-dd HH:mm；清空也可直接
//     清空文本框，保存按原口径显式置空；
//   - 校验与归一化仍由 saveEdit 负责，存储口径不变。
//
// 为什么不用官方 ui/datepicker / ui/timepicker（v0.6.9+）：它们是「按钮 +
// ui.Popover 弹出层」，而 Popover 叠在 Modal 上收不到指针输入。v0.6.12 实测：
// 月格命中在控件树里全部 covered（driver.HitTest 命不中日格），原始坐标点击被
// 弹层面板表面吞掉；同一弹窗里 ui.Select 的下拉正常（select.go 用「当前层+1」
// 挂弹列表，Popover 没有对应处理），框架自身也没有 Popover-in-Modal 的测试。
// v0.6.7 时代的同款限制见 .docs/2026-12-07-date-time-editor。官方组件在裸页面
// 可用，待框架补齐 Modal 内弹层后可再评估切回。

import (
	"fmt"
	"strconv"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 面板回填目标。
const (
	dateTargetStart = "start"
	dateTargetDue   = "due"
)

// dueDefaultHour 到期只选到日时的默认钟点（沿用旧面板口径）。
const dueDefaultHour = 9

// panelWeekdays 面板星期头（周一开头，与日历页一致）。
var panelWeekdays = [7]string{"一", "二", "三", "四", "五", "六", "日"}

// panelHourValues / panelMinuteValues 时/分下拉的值。ui.Select 绑定值本身
// （[]int），选项文案由 label 函数给出；文案带单位词，避免与日格的日号可达名
// 撞车（测试与无头脚本都按名点击）。
var (
	panelHourValues = func() []int {
		values := make([]int, 24)
		for i := range values {
			values[i] = i
		}
		return values
	}()
	panelMinuteValues = func() []int {
		values := make([]int, 60)
		for i := range values {
			values[i] = i
		}
		return values
	}()
)

// panelHourLabel / panelMinuteLabel 时/分选项文案（静态函数，每帧零分配）。
func panelHourLabel(value int) string   { return strconv.Itoa(value) + "时" }
func panelMinuteLabel(value int) string { return strconv.Itoa(value) + "分" }

// panelToday 今天（本地零点）。
func panelToday() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
}

// toggleDatePanel 点「选择日期」按钮：同一目标再点收起，否则按目标打开。
func (m *model) toggleDatePanel(target string) {
	if m.editDatePanelOpen && m.editDatePanelTarget == target {
		m.closeDatePanel()
		return
	}
	m.openDatePanel(target)
}

// openDatePanel 打开面板并从目标字段初始化缓冲：字段为空回退今天与 09:00
// （沿用旧面板行为）。
func (m *model) openDatePanel(target string) {
	m.editDatePanelOpen = true
	m.editDatePanelTarget = target
	m.panelDate = panelToday()
	m.panelHour, m.panelMinute = dueDefaultHour, 0
	switch target {
	case dateTargetDue:
		if parsed, err := time.ParseInLocation(localTimeLayout, m.editDue, time.Local); err == nil {
			m.panelDate = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.Local)
			m.panelHour, m.panelMinute = parsed.Hour(), parsed.Minute()
		}
	default:
		if parsed, err := time.ParseInLocation(localDateLayout, m.editStart, time.Local); err == nil {
			m.panelDate = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.Local)
		}
	}
	m.editDatePanelMonth = firstOfMonth(m.panelDate)
}

// closeDatePanel 收起面板（编辑弹窗关闭时也调用，见 endEdit）。
func (m *model) closeDatePanel() {
	m.editDatePanelOpen = false
	m.editDatePanelTarget = ""
}

// applyDatePanel 把面板缓冲写回目标字段。
func (m *model) applyDatePanel() {
	switch m.editDatePanelTarget {
	case dateTargetDue:
		m.editDue = m.panelDate.Format(localDateLayout) + " " + m.duePanelClockText()
	default:
		m.editStart = m.panelDate.Format(localDateLayout)
	}
}

// duePanelClockText 钟点缓冲 → HH:mm 文本。
func (m *model) duePanelClockText() string {
	return fmt.Sprintf("%02d:%02d", m.panelHour, m.panelMinute)
}

// pickPanelDay 点日格：已选日期换为该天并写回（不收起，到期可继续选时分）。
func (m *model) pickPanelDay(date time.Time) {
	m.panelDate = date
	m.applyDatePanel()
}

// panelSetToday 「今天」：日期换今天并写回（钟点保持已选）。
func (m *model) panelSetToday() {
	m.panelDate = panelToday()
	m.applyDatePanel()
}

// panelSetNow 「现在」（仅到期）：日期换今天、钟点换当前时分并写回。
func (m *model) panelSetNow() {
	m.panelDate = panelToday()
	now := time.Now()
	m.panelHour, m.panelMinute = now.Hour(), now.Minute()
	m.applyDatePanel()
}

// panelClear 「清空」：清空目标字段并收起。
func (m *model) panelClear() {
	if m.editDatePanelTarget == dateTargetDue {
		m.editDue = ""
	} else {
		m.editStart = ""
	}
	m.closeDatePanel()
}

// panelShiftMonth 年月导航：±1 月（跨年自动进位）。
func (m *model) panelShiftMonth(delta int) {
	m.editDatePanelMonth = m.editDatePanelMonth.AddDate(0, delta, 0)
}

// datePanelBody 面板主体（编辑弹窗内联声明，宽随弹窗主体）。
func (m *model) datePanelBody(c ui.C) {
	title := "开始日期"
	if m.editDatePanelTarget == dateTargetDue {
		title = "到期时间"
	}
	first := m.editDatePanelMonth
	offset := calLeadingCells(first)
	days := calDaysInMonth(first)
	cells := calCellCount(offset, days)
	today := panelToday()

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12).Weight(gfx.WeightMedium)

		// 年月导航
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(c, "上一月").Small().Ghost().Clicked() {
				m.panelShiftMonth(-1)
			}
			ui.Text(c, first.Format("2006年1月")).Grow(1).TextCenter()
			if ui.Button(c, "下一月").Small().Ghost().Clicked() {
				m.panelShiftMonth(1)
			}
		})

		// 星期头 + 日格：只画本月，前后补齐位置留空格对齐；今天描边、
		// 已选实心主色、其余幽灵样式。日格键 = 日号（面板内唯一）。
		ui.Row(c).FillWidth().Gap(2).Children(func() {
			for _, name := range panelWeekdays {
				ui.Row(c).Width(editDayCell).Height(editDayCell * 2 / 3).Center().Children(func() {
					ui.Text(c, name).FontSize(12).Muted()
				})
			}
		})
		// 日格：周行包一层 Gap(2) 的列，周间距与列间距一致（外层面板 Gap(8)
		// 只隔开导航/星期头/操作行这些区块）。
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for week := range cells / 7 {
				ui.Row(c).FillWidth().Gap(2).Children(func() {
					for i := range 7 {
						day := week*7 + i + 1 - offset
						if day < 1 || day > days {
							ui.Row(c).Width(editDayCell).Height(editDayCell)
							continue
						}
						date := time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.Local)
						var cell ui.Box
						switch {
						case sameCalDate(date, m.panelDate):
							cell = ui.Button(c.KeyInt(day), strconv.Itoa(day)) // 实心 = 已选
						case sameCalDate(date, today):
							cell = ui.Button(c.KeyInt(day), strconv.Itoa(day)).Outline()
						default:
							cell = ui.Button(c.KeyInt(day), strconv.Itoa(day)).Ghost()
						}
						if cell.Width(editDayCell).Height(editDayCell).Clicked() {
							m.pickPanelDay(date)
						}
					}
				})
			}
		})

		// 到期目标：时/分下拉（ui.Select 在 Modal 内可正常弹出）
		if m.editDatePanelTarget == dateTargetDue {
			ui.Row(c).FillWidth().Gap(12).Items(ui.Center).Children(func() {
				ui.Text(c, "时间").FontSize(12)
				if ui.Select(c, &m.panelHour, panelHourValues, panelHourLabel).Width(editClockSelect).Label("钟点").Changed() {
					m.applyDatePanel()
				}
				if ui.Select(c, &m.panelMinute, panelMinuteValues, panelMinuteLabel).Width(editClockSelect).Label("分钟").Changed() {
					m.applyDatePanel()
				}
			})
		}

		// 快捷操作
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if ui.Button(c, "今天").Small().Ghost().Clicked() {
				m.panelSetToday()
			}
			if m.editDatePanelTarget == dateTargetDue {
				if ui.Button(c, "现在").Small().Ghost().Clicked() {
					m.panelSetNow()
				}
			}
			ui.Spacer(c)
			if ui.Button(c, "清空").Small().Ghost().Clicked() {
				m.panelClear()
			}
			// 完成用次级样式：主色留给页脚的「保存」，一个视图一个主按钮。
			if ui.Button(c, "完成").Small().Secondary().Clicked() {
				m.closeDatePanel()
			}
		})
	})
}

// editDayCell 日格边长：7 格 × 56 + 6 × 2 间距 = 404，编辑弹窗主体宽约 432 内放得下。
const editDayCell float32 = 56

// editClockSelect 时/分下拉宽度。
const editClockSelect float32 = 88
