# 规格：应用内更新安装（in-app-update）

> 2026-12-11 · combo 流程闸门 1 产出 · 状态：待用户确认

## 背景与目标

todo-mcp 以单 exe 分发（GitHub Release：Windows zip 便携包 + NSIS setup.exe，另三端存档）。当前升级只能手动去 Release 页下载替换，无任何应用内感知。本功能给 GUI 加**检查更新 + 一键下载安装**：设置页查看当前版本、检查新版本、一键下载并替换自身重启；启动时每日一次静默检查，有新版 toast 提醒。

更新源：GitHub Releases API `https://api.github.com/repos/linCoder96/todo-mcp/releases/latest`（api.github.com 实测可达；git 通道状态无关）。

安装方式（Windows，**全 zip 覆盖方案**）：
1. 按 `runtime.GOARCH` 从 latest release 的 assets 中选 `todo-mcp-<tag>-windows-<arch>.zip` 下载到临时目录；
2. 解压出 `todo-mcp.exe`；
3. 自替换三步：当前 exe 改名 `todo-mcp.exe.old`（Windows 允许运行中改名）→ 新 exe 移到原路径 → `cmd /c timeout /t 1 & start todo-mcp.exe`（隐藏窗口）延迟启动新进程后旧进程退出；
4. 新进程启动时若发现自身旁有 `.old` 残留则删除。

该方案对 setup.exe 用户同样生效：覆盖 `$INSTDIR\todo-mcp.exe` 与当初 NSIS 装的同一文件，注册表/快捷方式/卸载器无需重写。

## 需求范围

- **R1 版本暴露**：`-X main.version` 注入的版本传到 guiweb；设置页显示「当前版本」（本地构建为空显示「开发构建」，仍允许检查更新）。
- **R2 检查更新**：`CheckUpdate()` 调 GitHub API，语义版本比较，返回 `{current, latest, hasUpdate, notes, downloadUrl}`。无网/超时/限流返回明确错误。开发构建（版本为空）按未知版本处理，仍可检查并安装最新发布版本（安装前显式确认）。
- **R3 一键安装（仅 Windows）**：`ApplyUpdate()` 下载（进度事件推前端）→ 解压 → 自替换 → 重启。托盘常驻下 `app.Quit()` 真正退出。
- **R4 设置页「关于与更新」卡片**：当前版本、检查按钮、更新说明、下载进度条、完成后提示重启。
- **R5 启动静默检查**：前端 localStorage 每日节流（当天已查过不再查），有更新 toast 一次；手动按钮不受节流。
- **R6 非降级平台提示**：macOS/Linux 检查可用，安装按钮替换为「打开下载页」。

## 非目标

- macOS/Linux 的一键安装（.app bundle / tar / deb 替换差异大，本期只做提示跳转）
- setup.exe 静默安装通道（zip 覆盖已覆盖 setup 用户，见上）
- SHA256 校验与代码签名（HTTPS + 官方 API 端点足够本期；后续可加 checksums）
- 后台定时轮询（仅启动每日一次 + 手动）
- 回滚 UI（`.old` 保留供手动回滚，不做界面）
- 移动端页面更新入口（浏览器访问，不涉及 exe）
- MCP 模式更新（`--mcp` 分发不装配任何更新逻辑）

## 架构约束（沿项目红线）

- 新包 `app/update` 纯 Go：`net/http` + `archive/zip` 标准库，零新依赖；**不 import wails**，事件出口由 guiweb 装配注入（同 app/ai 形态）。
- MCP 模式零影响：main.go `--mcp` 分发不触碰 update 装配。
- 用户数据零风险：更新只动 exe 自身文件，不碰 `%APPDATA%\todo-mcp`。

## 验收清单

| # | AC | 验证方式 |
|---|----|---------|
| 1 | Given version 为空（本地构建），When CheckUpdate，Then 正常请求 API、hasUpdate=true、Current 回显空串 | httptest 模拟 API 单测 |
| 2 | Given 当前 v0.6.0、API 返回 v0.7.0，When CheckUpdate，Then hasUpdate=true 且 latest/notes/downloadUrl 正确 | httptest 模拟 API 单测 |
| 3 | Given 当前版本=latest，When CheckUpdate，Then hasUpdate=false | 同上 |
| 4 | Given v0.10.0 vs v0.9.0，When 比较版本，Then 判定 0.10.0 > 0.9.0（数字比较非字典序） | 纯函数单测 |
| 5 | Given 合法 zip（含 todo-mcp.exe），When 下载解压，Then exe 落临时目录、字节完整 | httptest 假 zip 单测 |
| 6 | Given 自替换流程，Then 旧 exe 改名 .old、新 exe 就位、延迟重启命令正确构造、新进程启动清理 .old | 单测：替换各步骤用临时文件演练 + 注入 executor 断言命令 |
| 7 | Given 设置页更新卡片，Then 显示当前版本、检查按钮可触发、错误/无更新/有更新三态文案正确 | vitest（逻辑层）+ CDP 冒烟截图 |
| 8 | Given 启动静默检查，Then 当日已查不再查（节流）、有更新 toast 一次 | vitest（节流纯函数） |
| 9 | 全量回归：go test / vitest / 双端构建全绿 | `go test ./... -p 1`、`npm run test`、`npm run build`、`go build` |
| 10 | MCP 模式不装配更新逻辑，不发起网络请求 | 代码审查 + 既有入口测试保持全绿 |
