# 需求基线：三端（Linux / Windows / macOS）支持

- 日期：2026-12-04
- 短名：cross-platform
- 分支：无（master 直接改）

## 1. 分发目标与产物矩阵

要点：现状仅 windows/amd64（README/mcp.md 明示「仅提供 windows/amd64 构建」）；代码层经核查已平台无关（`app/store/db.go:15` 用 `os.UserConfigDir()`，纯 Go SQLite，Viva 托盘/单实例三端统一）。

决策：
- 增加 GitHub Actions 发布流水线：推送 `v*` tag 自动出全平台包并创建 Release。
- 产物矩阵：
  | 平台 | 架构 | 格式 |
  |---|---|---|
  | windows | amd64 + arm64 | nsis + zip |
  | linux | amd64 + arm64 | tar.gz + deb |
  | darwin | amd64 + arm64 | zip + dmg |
- macOS 不签名不公证（`viva package` 的签名能力保留，未来有 Apple 开发者账号时以 `APPLE_SIGNING_IDENTITY` 等环境变量启用）。
- CI 打包前将 viva.toml 的 `version` 改写为 tag 去掉 `v` 前缀的值，产物名与 tag 一致。

改动范围：新增 `.github/workflows/release.yml`；不改 Go 代码。

## 2. 打包配置（viva.toml）

要点：viva.toml 现只有 `[app]` 段；viva@v0.6.7 支持的键见 `tools/manifest/manifest.go:225-272`。deb 打包 maintainer 必填（格式 `Name <email>`），缺省 Linux 菜单类别 Utility。

决策：补三段——
- `[mac] category = "public.app-category.productivity"`（min_system 不设，取默认 macOS 12）
- `[windows] publisher = "linCoder96"`
- `[linux]`：category=Utility、comment、maintainer=`linCoder96 <linCoder96@users.noreply.github.com>`、homepage

改动范围：`viva.toml`。

## 3. 数据目录口径

要点：`os.UserConfigDir()` 三端分别为 `%APPDATA%`、`~/Library/Application Support`、`~/.config`（Linux 端 XDG_CONFIG_HOME 可覆盖）。

决策：三端统一沿用，零代码改动；Linux 数据落在 `~/.config/todo-mcp/`，不做 XDG 数据目录（`~/.local/share`）区分，不改存量路径。

改动范围：无代码改动；README 与 docs/mcp.md 补三平台数据目录表。

## 4. Linux 运行形态

要点：Viva Linux 默认构建为 X11 客户端（动态加载系统 XCB/Pango/Cairo，Vulkan 可选缺则 CPU 渲染），Wayland 会话经 XWayland；`-tags vivagtk` 才是原生 Wayland（需系统 GTK3）。

决策：仅出默认 X11 包；不额外出 vivagtk 包。文档写明运行时依赖与托盘限制（GNOME 默认无 StatusNotifier，需 AppIndicator 扩展；Windows 11 托盘可能先进溢出区）。

改动范围：README/docs 说明段；不出额外构建目标。

## 5. 文档三平台化

决策：README.md 与 docs/mcp.md 更新——
- 平台徽章与「单 exe 双模式的 Windows 桌面应用」表述改三端
- 数据目录、Claude Desktop 配置路径、MCP 测试库环境变量重定向（Windows=`APPDATA`、Linux=`XDG_CONFIG_HOME`、macOS=`HOME`）按平台列表
- 安装方式增加 GitHub Release 下载表；源码构建命令带 `--target/--arch`
- 「说明」改三端口径（含 mac 未签名首启右键打开、macOS 12+、Linux 依赖）

改动范围：`README.md`、`docs/mcp.md`。不改 Go 代码、不动 legacy/。

## 测试

- `viva doctor`：viva.toml 合法性。
- 本机实出包冒烟：`viva package --target windows --format nsis,zip`、`viva package --target linux --format tar.gz,deb`（Windows 主机可交叉出 Linux 包，cgo 默认禁用）。
- workflow YAML 语法解析。
- darwin 出包无法在 Windows 主机验证，仅能由 CI 验证（已明示限制）。

## 未决

无。可开始实现。

## 汇总表

| 议题 | 决策 | 状态 |
|---|---|---|
| 分发目标 | GitHub Actions 推 `v*` tag 自动出全平台包 + Release | 已实现（release.yml） |
| 产物矩阵 | 三平台全 amd64+arm64 双架构：windows=nsis+zip；linux=tar.gz+deb；darwin=zip+dmg | 已实现（六路矩阵） |
| macOS 签名 | 不签名；文档保留 APPLE_* 启用说明 | 已实现 |
| viva.toml | 补 [mac]/[windows]/[linux] 三段打包元数据 | 已实现并验证（viva doctor valid + 实出包） |
| 数据目录 | 三端沿用 os.UserConfigDir，零代码改动 | 已确认 |
| Linux 形态 | 仅默认 X11 包；Wayland 经 XWayland | 已确认 |
| 文档三平台化 | README.md + docs/mcp.md：徽章、安装表、数据目录表、配置路径表、env 重定向、说明段 | 已实现 |

已验证（2026-12-04，Windows 主机）：`viva doctor` 全绿（viva.toml valid）；workflow YAML 解析通过、六路矩阵正确；本机实出包冒烟全通过——linux/amd64 产出 `tar.gz`+`deb`，windows/amd64 产出 NSIS `setup.exe`+`.zip`，windows/arm64 产出 arm64 exe（14.67 MiB）的 `.zip`，linux/arm64 产出 `todo-mcp_0.1.0_arm64.deb`（arm64 产物已清理）。darwin 出包依赖 Cocoa/cgo，无法在 Windows 主机验证，由 CI 的 macos runner 承担。
