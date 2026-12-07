package gui

// 编辑任务弹窗的日期时间面板（2026-12-07）：
//   - 点「选择开始日期 / 选择到期日期」在编辑主体顶部展开面板；
//   - 面板内是日期（yyyy-MM-dd）与时间（HH:mm）两个输入框，配「今天 / 现在」快捷；
//   - 清空目标字段并收起，完成收起；
//   - 只写 editStart/editDue 缓冲，校验与归一化仍由 saveEdit 负责。

import (
	"time"

	"github.com/vivaui/viva/ui"
)

const (
	dateTargetStart = "start"
	dateTargetDue   = "due"
)

// openDatePanel 打开面板并从目标字段初始化缓冲；空值回退今天与 09:00。
func (m *model) openDatePanel(target string) {
	m.datePanelOpen = true
	m.datePanelTarget = target
	now := time.Now()
	m.pickerDate = now.Format(localDateLayout)
	m.pickerTime = "09:00"
	if target == dateTargetDue {
		if parsed, err := time.ParseInLocation(localTimeLayout, m.editDue, time.Local); err == nil {
			m.pickerDate = parsed.Format(localDateLayout)
			m.pickerTime = parsed.Format("15:04")
		}
		return
	}
	if parsed, err := time.ParseInLocation(localDateLayout, m.editStart, time.Local); err == nil {
		m.pickerDate = parsed.Format(localDateLayout)
	}
}

// closeDatePanel 在编辑弹窗关闭（保存/取消/Esc/遮罩）时清理面板状态。
func (m *model) closeDatePanel() {
	m.datePanelOpen = false
	m.datePanelTarget = ""
}

// applyDatePanel 把面板缓冲写回目标字段。
func (m *model) applyDatePanel() {
	if m.datePanelTarget == dateTargetDue {
		m.editDue = m.pickerDate + " " + m.pickerTime
		return
	}
	m.editStart = m.pickerDate
}

// clearDatePanelField 清空目标字段并收起面板。
func (m *model) clearDatePanelField() {
	if m.datePanelTarget == dateTargetDue {
		m.editDue = ""
	} else {
		m.editStart = ""
	}
	m.datePanelOpen = false
}

// nowDatePanelField 填入当前日期；到期面板同时填当前时分。
func (m *model) nowDatePanelField() {
	now := time.Now()
	m.pickerDate = now.Format(localDateLayout)
	if m.datePanelTarget == dateTargetDue {
		m.pickerTime = now.Format("15:04")
	}
	m.applyDatePanel()
}

// datePanelBody 声明面板内容（2026-12-07）：日期/时间输入框 + 快捷按钮。
func (m *model) datePanelBody(c ui.C) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		ui.Row(c).FillWidth().Gap(10).Items(ui.End).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "日期").FontSize(11).Muted()
				if ui.TextField(c, &m.pickerDate, "日期", "yyyy-MM-dd").FillWidth().Changed() {
					m.applyDatePanel()
				}
			})
			if m.datePanelTarget == dateTargetDue {
				ui.Column(c).Width(110).Gap(2).Children(func() {
					ui.Text(c, "时间").FontSize(11).Muted()
					if ui.TextField(c, &m.pickerTime, "时间", "HH:mm").FillWidth().Changed() {
						m.applyDatePanel()
					}
				})
			}
		})
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			if ui.Button(c, "今天").Small().Ghost().Clicked() {
				m.pickerDate = time.Now().Format(localDateLayout)
				m.applyDatePanel()
			}
			if m.datePanelTarget == dateTargetDue {
				if ui.Button(c, "现在").Small().Ghost().Clicked() {
					m.nowDatePanelField()
				}
			}
			if ui.Button(c, "清空").Small().Ghost().Clicked() {
				m.clearDatePanelField()
			}
		})
	})
}
