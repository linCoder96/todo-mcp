# Viva v0.6.12 升级 · 讨论流水

- 日期：2026-12-07
- 短名：viva-upgrade
- 来源：2026-12-07 迭代方向调研（方向 A「地基迭代」第 1 条）

## 第 1 轮：命中面预判

- grep 全仓对 upgrading.md 列出的破坏性变更逐条比对：预计只命中 Modal/Popover 共 7 处调用点；`ui.Table`、`StartFileDrag`、`WithID` 系列、`AlertDialog`、`TitlebarInsets`、`ui.Run` 均未使用。
- 决策：一次升到 v0.6.12；go-sdk 与 sqlite 不动。

## 第 2 轮：迁移

- `go get viva@v0.6.12` 后 `go build` 报错恰好 7 处，与预判完全一致，全部在 `page.go`。
- 关键取舍：筛选/排序/分组三个面板用 `ui.PopoverSpec{Align: ui.Start}`（包级 `startPopover`，每帧零分配）。upgrading.md 明示 v0.6.9 起零值 spec 居中、旧行为是起始对齐——不写 `Align` 三个面板会整体右移，与锚点按钮错位。
- `viva vet`（v0.6.12）零告警；139 测试全绿。

## 第 3 轮：无头前后对比与「假回归」甄别

方法论：main（升级前）分支建临时 worktree 构建无头 exe，与升级后构建用**同一脚本、各自独立临时库**跑 9 幅截图；先 md5 粗筛（3 幅逐字节一致），再像素级 blob 定位、最后逐像素颜色归因。

疑点与甄别过程（两条都先被读图模型带偏、后被像素分析纠正）：

1. **「焦点环消失」**：读图模型先报告「新版聚焦框没有蓝色边框和光标」。像素归因确认：边框确实蓝→灰（AutoFocus/点击聚焦不画环，Tab 聚焦两版都有环），但**光标两版逐字节一致**（文字后 1 逻辑像素暗簇，位置相同）。读框架源码 `internal/interaction/focus.go`：v0.6.12 新增 `initialRing`，`KeyboardFocus() = keyboardFocus || initialRing`，`initialRing` 需要 scope 级 `InitialFocusVisible()` 请求——即 `:focus-visible` 语义收紧，属框架有意行为而非回归。键盘用户的定位指示仍在：光标（真实窗口闪烁）+ Tab 环。
2. **「AutoFocus 弹窗光标消失」**：06-edit 标题框像素归因出现「黑→白」183px 且起点恰在文字末尾（光标位置）。结合两组探针：点击+输入后的光标两版一致且亮；AutoFocus 未再输入时光标灭。结论：v0.6.12 修正了「光标闪烁时序」（release notes "Fixed input focus and caret timing"），闪烁相位从输入事件起算，AutoFocus 后未输入时初始相位为灭；无头模式命令之间帧循环静止，把闪烁中的灭相位冻结进截图。真实窗口帧循环常驻，光标正常闪烁——定性为快照口径差异，非绘制缺失。
3. 其余差异：对话框底部按钮最小宽度（v0.6.12 有意）、Popover 锚点 hover 不残留（v0.6.10 修复）、拖拽把手 glyph 微差。

结论：**无功能性回归**；全部差异为框架有意行为或快照口径，逐条落档 requirements §4。

## 遗留与后续任务的关联

- v0.6.8 release notes 明确修复「dialog/drawer/popover 内的 Select 不再误关外层」，v0.6.12 `base/popover.go` 有 `popoverPart` 让面板内的 Select/Combobox/Menu 开在面板上一层——旧记忆「Popover 内 Select 点不中」（2026-11-25，v0.6.7 实测）在新版很可能不复存在。日期时间组件任务（下一条）若用 Popover 承载 picker，需先用无头点击探针验证该修复，并更新对应项目记忆。
- `TextField.OnPaste`、`DropFiles`、`Breakpoint`、`Pose`/`Glide` 是后续「UI 美化 / 移动就绪」迭代的现成素材。
