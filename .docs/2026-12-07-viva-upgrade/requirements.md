# 需求基线：Viva v0.6.7 → v0.6.12 升级

- 日期：2026-12-07
- 短名：viva-upgrade
- 分支：v0.2.0-foundation
- 状态：已实现并验证（过程见 discussion-log）

## 1. 目标

GUI 框架从 `github.com/vivaui/viva` v0.6.7 升到 v0.6.12（跨 v0.6.8 / v0.6.9 / v0.6.10 / v0.6.12 四个发布），为后续迭代解锁：

- `ui/datepicker` + `ui/timepicker`（2026-12-07 日期时间组件任务的直接前置）；
- 响应式布局（`Box.From` / `Breakpoint`）与触控输入（44px 触达、点按放光标、长按）——移动就绪目标的前置；
- `TextField.OnPaste`（文本框粘贴拦截，可解「文本框吃掉 Ctrl+V」旧约束）、`DropFiles`、`Pose`/`Glide` 动效、`VIVA_TRACE=1` 帧成因追踪。

## 2. 决策

| 议题 | 决策 |
|---|---|
| 目标版本 | 一次升到 v0.6.12，不逐版本停留；升级指南（upgrading.md v0.2.2→v0.6.12 相关小节）与四版 release notes 通读后确认命中面 |
| 其它依赖 | MCP go-sdk v1.8.0、modernc.org/sqlite v1.63.0 本次不动，缩小变量 |
| AGENTS.md / skill 文档 | 用 v0.6.12 模块内模板整体重生成（旧文件与 v0.6.7 模板逐字一致、无定制内容，纯替换无信息丢失） |
| 文档源 | `.claude/skills/building-with-viva` 与模块 `docs/skills/building-with-viva` 保持同源拷贝 |

## 3. 破坏性变更实际命中面（全部在 `app/gui/page.go`，7 处）

| 调用点 | 迁移 |
|---|---|
| 字段弹窗 `ui.Modal`（无 spec，`page.go:188`） | 补 `ui.ModalSpec{}`（v0.6.9 起 spec 必填，参数序 open→title→spec→body→footer） |
| 编辑弹窗 / 日期面板 `ui.ModalWith` | 改名 `ui.Modal`，实参序不变 |
| 列设置 `ui.PopoverWith` | 改名 `ui.Popover`，`open` 移到 spec 之前 |
| 筛选/排序/分组 3 处无 spec `ui.Popover` | 补包级 `startPopover = ui.PopoverSpec{Align: ui.Start}`：v0.6.8 前无 spec 面板与锚点起始边对齐，v0.6.9 起零值 spec 居中，显式 `Align: ui.Start` 保持原位置 |

未命中（核对过，无需改动）：`ui.Table` 全套（项目自绘表格，未用框架 Table）、`StartFileDrag`、`TextFieldID` 等 `WithID` 系列、`AlertDialog`、`TitlebarInsets`、`ui.Run` 签名（走 `ui.OpenWindow`）。

## 4. 升级前后无头像素对比（同一脚本、各自独立临时库）

- 9 幅截图：**日历、仪表盘、设置三页逐字节一致**；任务清单/筛选/列设置/排序/分组/编辑弹窗 6 幅有差异。
- 差异全部定性为框架有意行为，逐像素颜色归因（before色→after色）核实：

| 差异 | 归因 | 依据 |
|---|---|---|
| 点击/AutoFocus 聚焦的文本框不再画蓝色焦点边框（Tab 键盘聚焦仍画，实测两版都有环） | `:focus-visible` 语义收紧：v0.6.12 `Focus` 增加 `initialRing`，仅键盘导航或 scope 显式 `InitialFocusVisible` 时画环 | `internal/interaction/focus.go:55-57,196` |
| 对话框底部「保存/取消」最小宽度 48→64，整体左移 32px | v0.6.12 有意（release notes："Dialog footers … consistent minimum width for action buttons"） | 控件树实测 x552→520、w48→64 |
| Popover 打开期间锚点按钮的 hover 底色不再残留（244 灰→255 白） | v0.6.10 修复「静止指针下的 hover」；面板打开后指针悬停于面板而非锚点 | 02-filter 像素归因 |
| 列设置面板拖拽把手 glyph 4 像素级差异 | 图标绘制微调 | 像素 blob 分析 |

- 光标（caret）：点击+输入后的字段光标两版**逐字节一致**（文字后 1 逻辑像素暗簇）；编辑弹窗标题框（AutoFocus）在无头静态截图中 before 亮、after 灭——判断为光标闪烁初始相位差异叠加无头模式帧循环静止，属快照口径而非绘制缺失（见 discussion-log 第 3 轮）。
- 已知旧问题升级前后一致、未在本任务范围：880 宽下任务行「删除」按钮裁剪 7px、仪表盘维度下拉无可达名、仪表盘刻度「1.0」溢出。

## 5. 验证

- `go build ./...`、`go vet ./...`、`go tool viva vet`（v0.6.12 CLI）：全绿。
- `go test ./... -count=1 -p 1`：139 个测试函数全绿。
- 无头 `expect named` / `layout` 与升级前同口径（3 个已知旧问题不变）。

## 6. 未验证

- 真实窗口表现：GPU 渲染、托盘、剪贴板、IME、光标闪烁（无头模式没有平台文本编辑器，光标由字段自绘；真实 Windows 窗口的光标由平台绘制层负责，无头差异不构成回归证据，但真实窗口未实测）。
- `Ghost().Destructive()`（附件删除按钮）观感：v0.6.12 `base/box.go:467` 注释明确「Ghost 后 Destructive = 实心红色按钮」，与 v0.6.7 行为一致，未截图核对。
- `viva dev` 热重载未试。
