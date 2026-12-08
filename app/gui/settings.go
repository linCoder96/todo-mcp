package gui

// 设置页（2026-12-07，任务「左下角新增设置按钮，添加外观主题设置和 mcp 安装介绍」）：
// 参照常见桌面应用的设置形态——主区域里左侧子导航（外观 / MCP），右侧内容；
// 入口是左侧主导航底部的「设置」按钮，点任一主导航页签即离开设置。

import (
	"os"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 主题模式（沿用 app_prefs 的 JSON 列持久化）。空串是旧偏好/首启：按跟随系统处理。
const (
	themeModeSystem = "system"
	themeModeLight  = "light"
	themeModeDark   = "dark"
)

// settingsTabs 设置页的子导航（左侧竖排）。
var settingsTabs = []string{"外观", "MCP"}

// themeModeOption 一个主题选项：值、单选项文案、说明。
type themeModeOption struct {
	value string
	label string
	hint  string
}

var themeModeOptions = []themeModeOption{
	{themeModeSystem, "跟随系统", "随操作系统外观在浅色 / 深色之间切换（默认）"},
	{themeModeLight, "浅色", "始终使用浅色主题"},
	{themeModeDark, "深色", "始终使用深色主题"},
}

// mcpToolNames 设置页 MCP 接入里列出的工具名（与 app/mcp 注册的工具一致，
// 共 16 个；增删工具时同步这里）。
var mcpToolNames = []string{
	"create_task", "list_tasks", "update_task", "complete_task",
	"archive_task", "unarchive_task", "remove_task",
	"create_field", "list_fields", "update_field", "remove_field",
	"attach_file", "attach_file_ref", "remove_file",
	"attach_image", "remove_image",
}

// mcpConfigTemplate MCP 客户端配置片段：%s 处填当前可执行文件路径（JSON 转义后）。
const mcpConfigTemplate = `{
  "mcpServers": {
    "todo": {
      "command": "%s",
      "args": ["--mcp"]
    }
  }
}`

// applyTheme 把主题偏好落地到 m.theme：light / dark 固定，其余按系统外观。
// 系统外观变化回调（gui.go 的 WatchSystemAppearance）也走这里——固定模式下
// 结果不变，跟随系统时实时切换。themeNow 是设置页展示的「当前生效」文案，
// 在这里算好，绘制只读（禁止每帧分配）。
//
// 注意调用时机（2026-12-08，macOS CI 暴露）：app.SystemAppearance() 在 macOS
// 上是同步 cgo 调用，没有窗口循环的进程里会阻塞。所以 newModel 阶段用
// applyThemeStatic（不查系统外观，先按浅色），等 gui.go 的 RunApplication /
// 设置页回调再调这里。
func (m *model) applyTheme() {
	switch m.themeMode {
	case themeModeLight:
		m.theme = gfx.LightTheme()
		m.themeNow = "浅色"
	case themeModeDark:
		m.theme = gfx.DarkTheme()
		m.themeNow = "深色"
	default:
		if app.SystemAppearance() == app.AppearanceDark {
			m.theme = gfx.DarkTheme()
			m.themeNow = "深色"
		} else {
			m.theme = gfx.LightTheme()
			m.themeNow = "浅色"
		}
	}
}

// applyThemeStatic 是 applyTheme 的不查系统版：light / dark 照常，system 先按
// 浅色（随后由 applyTheme 校正）。只用于窗口/驱动尚未就绪的建模阶段。
func (m *model) applyThemeStatic() {
	switch m.themeMode {
	case themeModeDark:
		m.theme = gfx.DarkTheme()
		m.themeNow = "深色"
	default:
		m.theme = gfx.LightTheme()
		m.themeNow = "浅色"
	}
}

// syncNativeAppearance 把主题偏好同步给系统自绘部分（macOS 标题栏、菜单、
// 文件对话框等）：跟随系统时交还系统（AppearanceUnknown）。
// 在 gui.go 主题初始化 / 系统外观回调与 setThemeMode 里调用，不在建模阶段调用。
func (m *model) syncNativeAppearance() {
	switch m.themeMode {
	case themeModeLight:
		app.SetNativeAppearance(app.AppearanceLight)
	case themeModeDark:
		app.SetNativeAppearance(app.AppearanceDark)
	default:
		app.SetNativeAppearance(app.AppearanceUnknown)
	}
}

// setThemeMode 选主题：立即生效并写进 app_prefs（失败只提示，下次变更再写）。
func (m *model) setThemeMode(mode string) {
	switch mode {
	case themeModeSystem, themeModeLight, themeModeDark:
		m.themeMode = mode
	default:
		m.themeMode = themeModeSystem
	}
	m.applyTheme()
	m.syncNativeAppearance()
	m.saveViewPrefs()
}

// ensureMCPMeta 首次进设置页时算好 MCP 接入的展示内容并缓存：
// 当前可执行文件路径、客户端配置 JSON、工具一览；绘制只读。
func (m *model) ensureMCPMeta() {
	if m.mcpConfigJSON != "" {
		return
	}
	path, err := os.Executable()
	if err != nil {
		path = "todo-mcp"
	}
	m.mcpExePath = path
	// Windows 路径在 JSON 里反斜杠要成对（与 README 同一提示）。
	quoted := strings.ReplaceAll(path, `\`, `\\`)
	m.mcpConfigJSON = strings.Replace(mcpConfigTemplate, "%s", quoted, 1)
	m.mcpToolsLine = strings.Join(mcpToolNames, "、")
}

// themeNowLabel 设置页「当前生效」文案：优先用 applyTheme 缓存，模型刚建出来
// （测试里没走 gui.go 的主题初始化）时兜底计算。
func (m *model) themeNowLabel() string {
	if m.themeNow != "" {
		return m.themeNow
	}
	if m.themeMode == themeModeDark {
		return "深色"
	}
	return "浅色"
}

// settingsPage 设置页主体：标题行 + 左侧子导航 + 右侧滚动内容。
func (m *model) settingsPage(c ui.C) {
	theme := c.Theme()
	small := theme.Metrics.FontSizeS
	ui.Column(c).Fill().Pad(16).Gap(12).Children(func() {
		ui.Row(c).Gap(12).Items(ui.Center).Children(func() {
			ui.Text(c, "设置").FontSize(20).Weight(gfx.WeightSemibold)
			ui.Text(c, "外观与 AI 接入").FontSize(small).Muted()
		})
		ui.Row(c).Grow(1).Gap(16).Children(func() {
			ui.Column(c).Width(140).Children(func() {
				if ui.Tabs(c, &m.settingsTab, settingsTabs, nil).Line().Vertical().Changed() {
					m.errorText = ""
				}
			})
			ui.Divider(c)
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).FillWidth().Gap(12).Children(func() {
					if m.settingsTab == settingsTabs[1] {
						m.settingsMCP(c)
						return
					}
					m.settingsAppearance(c)
				})
			})
		})
	})
}

// settingsAppearance 外观：主题三选一，点选立即生效并落库。
func (m *model) settingsAppearance(c ui.C) {
	theme := c.Theme()
	small := theme.Metrics.FontSizeS
	ui.Text(c, "主题").FontSize(16).Weight(gfx.WeightSemibold)
	ui.Text(c, "选择界面外观，改动立即生效并记住；默认跟随系统。").
		FontSize(small).Muted()
	ui.Column(c).Gap(8).Children(func() {
		for i := range themeModeOptions {
			opt := themeModeOptions[i]
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				if ui.Radio(c, &m.themeMode, opt.value, opt.label).Changed() {
					m.setThemeMode(m.themeMode)
				}
				ui.Text(c, opt.hint).FontSize(small).Muted()
			})
		}
	})
	ui.Text(c, "当前生效： "+m.themeNowLabel()).FontSize(small).Muted()
}

// settingsMCP MCP 接入：一段说明 + 可执行文件路径 + 客户端配置 JSON（可复制）+
// 接入步骤与工具一览。路径与 JSON 在 ensureMCPMeta 里算好缓存。
func (m *model) settingsMCP(c ui.C) {
	m.ensureMCPMeta()
	theme := c.Theme()
	small := theme.Metrics.FontSizeS
	ui.Text(c, "MCP 接入").FontSize(16).Weight(gfx.WeightSemibold)
	ui.Paragraph(c,
		"同一个可执行文件加 --mcp 参数就是 stdio MCP 服务器，AI 客户端通过它读写同一份 todo.db："+
			"GUI 里建的任务 AI 能查到，AI 建的任务约 2 秒内出现在窗口里。GUI 与 MCP 可同时运行。", 0).
		FontSize(small).Muted()

	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, "可执行文件").FontSize(small).Weight(gfx.WeightMedium)
		ui.Spacer(c)
		if ui.Button(c, "复制路径").Small().Ghost().Clicked() {
			m.copyToClipboard(m.mcpExePath, "已复制可执行文件路径")
		}
	})
	ui.Text(c, m.mcpExePath).Mono().FontSize(12).Muted()

	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, "客户端配置").FontSize(small).Weight(gfx.WeightMedium)
		ui.Spacer(c)
		if ui.Button(c, "复制配置").Small().Ghost().Clicked() {
			m.copyToClipboard(m.mcpConfigJSON, "已复制 MCP 配置")
		}
	})
	ui.Column(c).FillWidth().Pad(12).Radius(8).
		Border(1, theme.Border).Background(theme.Card).Children(func() {
		ui.Paragraph(c, m.mcpConfigJSON, 0).Mono().FontSize(12)
	})

	ui.Text(c, "接入三步").FontSize(small).Weight(gfx.WeightMedium)
	ui.Paragraph(c,
		"1. 把上面的 JSON 合并进 MCP 客户端的 mcpServers（如 Claude Desktop 的 "+
			"claude_desktop_config.json；Windows 路径反斜杠写成 \\\\）。\n"+
			"2. 重启客户端，让它拉起 todo 服务器。\n"+
			"3. 让 AI 调用 list_tasks / create_task 等工具即可操作同一份待办。", 0).
		FontSize(small)

	ui.Text(c, "工具（"+strconv.Itoa(len(mcpToolNames))+" 个）").FontSize(small).
		Weight(gfx.WeightMedium)
	ui.Paragraph(c, m.mcpToolsLine, 0).FontSize(small).Muted()
	ui.Paragraph(c,
		"提示：给 MCP 配置加 env 可让它操作隔离的测试库，与 GUI 的真实库互不干扰——"+
			"Windows 用 {\"APPDATA\": \"D:\\\\tmp\\\\todo-test\"}，Linux 用 {\"XDG_CONFIG_HOME\": \"/tmp/todo-test\"}，"+
			"macOS 用 {\"HOME\": \"/tmp/todo-test\"}。", 0).
		FontSize(small).Muted()
}

// copyToClipboard 复制一段文本并提示；失败进错误条（与文件引用复制同一套反馈）。
func (m *model) copyToClipboard(text, done string) {
	if err := app.SetClipboardText(text); err != nil {
		m.errorText = "复制失败：" + err.Error()
		return
	}
	m.toaster.Show(done, "", ui.ToastSuccess)
}

// openSettings 打开设置页：收起编辑弹窗/单元格编辑与错误条，避免它们压在设置页上。
func (m *model) openSettings() {
	m.settingsOpen = true
	m.errorText = ""
	m.endEdit()
	m.cancelCellEdit()
}
