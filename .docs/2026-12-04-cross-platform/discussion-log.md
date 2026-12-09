# 讨论流水：三端（Linux / Windows / macOS）支持

- 日期：2026-12-04
- 短名：cross-platform
- 需求原文：「添加支持linux windows mac 三端」

## 第 1 轮（2026-12-04）

### 现状核查（代码实证）

| 项 | 结论 | 依据 |
|---|---|---|
| 数据目录 | 已跨平台：`os.UserConfigDir()` — Windows=`%APPDATA%`、macOS=`~/Library/Application Support`、Linux=`~/.config` | `app/store/db.go:15-25` |
| SQLite | 纯 Go（modernc.org/sqlite，无 cgo），三平台可直接编译 | `app/store/db.go:9-10`、go.mod |
| 托盘 | Viva status item 三平台统一 API（mac 菜单栏 / Win 通知区域 / Linux StatusNotifier） | `.docs/2026-11-23-desktop-todo-mcp/design-viva.md` §2.1；模块 `app/status_item.go` |
| 单实例 | `app/singleinstance` 基于本地 socket / 命名管道，跨平台 | `app/gui/gui.go:57`；`go doc github.com/vivaui/viva/app/singleinstance` |
| MCP 模式 | stdio JSON-RPC，平台无关 | `main.go`、`app/mcp/` |

结论：**无需写平台分支代码**；工作在构建/打包配置与文档三平台化。

### 构建工具能力（viva 0.6.7 实测 --help 与模块文档）

- `viva build --target darwin|windows|linux --arch amd64|arm64`：macOS 走 cgo 连 Cocoa（**必须 Mac 上构建**）；Windows/Linux 默认禁 cgo，可在任意平台出包。
- `viva package`：darwin→`app/zip/dmg`；windows→`nsis/zip`（NSIS 需 makensis）；linux→`tar.gz(带安装脚本)/deb/rpm`。图标由 viva.toml 的 `assets/icon.png` 自动处理（Windows 资源注入支持 png/ico）。
- Linux 运行时：默认 X11 客户端（动态加载系统 XCB/Pango/Cairo），Vulkan 可选（无则 CPU 渲染），Wayland 经 XWayland；`-tags vivagtk` 为原生 Wayland 的 GTK3 shell（需系统 GTK3）。
- macOS 默认按 macOS 12 编译（`[mac] min_system`）。

### 设计选择（含推荐）

1. 交付范围：仅构建脚本+文档 vs 加 GitHub Actions 三平台矩阵自动出包。**推荐 CI**——mac 包只能在 macOS 上构建，本机是 Windows，CI 是唯一免 Mac 出 mac 包的路径。
2. 架构：mac 至少 arm64（Apple Silicon 主流），建议 amd64+arm64 都出；windows/linux 暂只 amd64。
3. Linux 包格式：tar.gz + deb（rpm 按需再加）。
4. macOS 签名：默认不签（无 Apple 开发者账号时未签名包下载后需右键打开绕过 Gatekeeper；`viva package` 签名/公证能力保留在文档中，有账号再启用）。
5. Linux 数据目录：沿用 `os.UserConfigDir()`=`~/.config/todo-mcp`（三端语义一致、零代码改动）；严格 XDG 数据目录（`~/.local/share`）需引入按 GOOS 分支。
6. Linux shell：出默认 X11 包（Wayland 经 XWayland），暂不额外出 vivagtk 包。

### 开放问题

- Q1 [open] 交付范围：只手动构建脚本+文档，还是加 GitHub Actions CI 三平台自动出包+Release？（推荐加 CI）
- Q2 [open] 目标架构：mac 是否 amd64+arm64 双包？windows/linux 是否需要 arm64？（推荐 mac 双包，win/linux 仅 amd64）
- Q3 [open] Linux 打包格式：tar.gz / +deb / +rpm？（推荐 tar.gz+deb）
- Q4 [open] macOS 签名：不签名，还是已有 Apple 开发者账号要配签名+公证？（推荐不签）
- Q5 [open] Linux 数据目录：沿用 `~/.config/todo-mcp` 还是改 XDG `~/.local/share/todo-mcp`？（推荐沿用，零代码改动）
- Q6 [open] Linux shell：仅默认 X11 包，还是加出 vivagtk Wayland 包？（推荐仅默认）

## 第 2 轮（2026-12-04）

### 开放问题决议（Ask 表单，用户逐项确认）

- Q1 [resolved] 交付范围=加 GitHub Actions 三平台矩阵 CI 自动出包+Release（用户选推荐项）。
- Q2 [resolved] 架构=mac amd64+arm64 双包；windows/linux 仅 amd64。
- Q3 [resolved] Linux 包格式=tar.gz+deb。
- Q4 [resolved] macOS 不签名；文档保留签名启用说明（`viva package` 原生支持 APPLE_* 环境变量）。
- Q5 [resolved] Linux 数据目录沿用 `os.UserConfigDir()`=`~/.config/todo-mcp`，零代码改动。
- Q6 [resolved] Linux 仅默认 X11 包（Wayland 经 XWayland），不额外出 vivagtk 包。

### 过程更正/补充

- 更正：本机 makensis 已安装（`viva doctor` 全绿），Windows NSIS 包本机可直接验证；讨论稿原假设本机缺 NSIS。
- 补充（代码实证 viva@v0.6.7 `cmd/viva/build.go:82-88`）：darwin 出包强制 CGO_ENABLED=1，Mac 上 clang 可出任一架构 → CI 单 macOS runner 即可出 mac amd64+arm64 双包。
- 补充（viva@v0.6.7 `tools/manifest/manifest.go:225-272` 实证）：viva.toml 支持 `[mac]`/`[windows]`/`[linux]` 表；deb 的 maintainer 必填（格式 `Name <email>`）；Linux 类别默认 Utility；产物命名 `{exe}-{version}-{target}-{arch}`，默认输出目录 `build/`。
- 决策：CI 打包前把 viva.toml 的 version 改写为 tag 版本，保证产物文件名与 tag 一致。

## 第 3 轮（2026-12-04）

### 变更：windows/linux 补 arm64（覆盖第 2 轮 Q2 的「仅 amd64」决议）

- 起因：用户问「Windows 没有支持跨架构打包 exe 吗」。核查证据：
  - viva@v0.6.7 官方平台文档 `website/content/guides/en/platforms.md:23`：Windows 支持 amd64 与 arm64，NSIS/zip 双架构打包。
  - purego v0.11.1 Tier 1 平台含 Windows amd64+arm64（README.md:33-37）。
  - viva 为 windows/arm64 的 Direct2D 文本 ABI 差异做了专门适配（`docs/windows-arm64-text-abi.md`），arm64 是一等维护目标。
  - 本机实测：`viva package --target windows --arch arm64 --format zip` 在 windows/amd64 主机 23 秒产出 14.67 MiB 的 arm64 exe（windows 出包默认禁 cgo，跨架构即普通 Go 交叉编译）。
- 决议 [resolved]：用户确认 windows/arm64 与 linux/arm64 都加进 CI 矩阵。产物矩阵变更为三平台全 amd64+arm64 双架构（六路）。
- 依据来源：用户 Ask 表单选择「both」。
