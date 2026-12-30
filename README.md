# todo-mcp

单 exe 双模式的跨平台桌面待办应用（Windows / macOS / Linux）：**GUI 给人用，MCP 给 AI 用，两边读写同一份 SQLite 数据**。你在窗口里看到的任务，AI 客户端（Claude Desktop / Cursor / ZCode 等）通过 MCP 也能查到、能建、能改；AI 建的任务约 2 秒内自动出现在窗口里。

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)
![UI](https://img.shields.io/badge/UI-Wails%20v3%20%2B%20WebView2-4C8BF5)
![Version](https://img.shields.io/badge/version-v0.9.4-green)

## 它解决什么问题

普通待办应用只有人能操作；接入 LLM 的待办又常常丢掉界面。todo-mcp 用「**单 exe 双模式**」把两边缝在一起：

| 启动方式 | 模式 | 说明 |
|---|---|---|
| `todo-mcp.exe` | GUI | 窗口 + 托盘常驻的待办客户端 |
| `todo-mcp.exe --mcp` | MCP | stdio MCP 服务器，供任意 AI 客户端调用 |

两种模式读写同一个数据库（数据目录下 `todo.db`，SQLite WAL，各平台路径见「用 GUI」），谁写入对方都看得见：

```
        ┌────────────┐  stdio (JSON-RPC)   ┌──────────────┐
        │ AI 客户端   │◄──────────────────►│ todo-mcp.exe │
        │ (宿主进程)  │                     │   --mcp      │
        └────────────┘                     └──────┬───────┘
                                            SQLite (WAL)
        ┌────────────┐   每 2 秒探测外部写入    │
        │ todo-mcp   │◄─────────────────────────┘
        │   GUI      │      <数据目录>/todo.db
        └────────────┘
```

## 功能总览

### GUI（Wails v3 + 系统 WebView，Vue 3 web 前端）

- **任务清单**：表格视图，列宽拖拽、行多选批量删除、行内编辑、逾期整行高亮、粘性分组头；标题列自适应剩余宽度
- **从聊天记录导入**（v0.9.3）：新建旁把微信 / 钉钉 / QQ 等聊天粘贴进来，由已配置的模型抽出待办（最多 20 条），勾选后写入标题和截止；附带的图片挂到第一条新建任务上
- **任务状态三态**（v0.6.0）：待开始 ○ / 进行中 ◐ / 已完成 ✓，行内一键流转；新建任务默认待开始，点开始或 agent 更新后才进入进行中
- **托盘常驻**：关闭窗口即隐藏到系统托盘（不退出），后台仍与 MCP 读写同一库；托盘左键切换显示/隐藏，右键菜单显示/隐藏/退出
- **单实例防多开**：重复启动把已运行实例的主窗口唤到前台，自己退出
- **任务动态**（v0.3.0）：详情抽屉顶部的评论时间线；AI 经 MCP 写入的进度/结论约 2 秒自动出现，可回评，行内「评 N」徽标直达抽屉
- **到期提醒**（v0.5.0）：托盘常驻时后台定时扫进行中任务，即将到期（60 分钟内）/ 新近逾期（24 小时内）以应用内通知提醒，同一任务的同一到期时间只提醒一次
- **单次定时执行**：定时面板选「单次」指定日期时间，到点自动调起内置 AI 助手会话，按任务要求用工具执行并在动态里记录结果；周期规则（每天/工作日/每周/每月/Cron）继续只用于日历展开
- **即时搜索**（v0.3.0）：工具栏搜索框，随输入即过滤标题/描述，与筛选条件叠加
- **自定义字段**：文本 / 单选 / 多选 / 数字 / 百分数 / 货币 / 进度 / 日期 8 类，弹窗内下拉选择类型；列的显示、排序（拖拽把手上移下移）、重命名、删除（二次确认）都在列设置面板完成
- **筛选 / 排序 / 分组**：多条件 AND 筛选（≤10 条）、多键排序、按任意字段分组，偏好落库重启不丢
- **归档与知识文档**：已完成任务归档后一键生成 Markdown 知识文档
- **Markdown 笔记**（v0.9.0）：独立「笔记」板块，真实 `.md` 文件保存在可配置本地目录（默认数据目录下 `notes/`，可指向已有笔记文件夹如 `D:\md`）；文件夹树 + 全文检索 + CodeMirror 6 编辑（行号 / SQL 围栏高亮）+ 双栏 / 源码 / 预览，自动保存与 Ctrl+S 落盘；MCP 提供 6 个笔记工具（AI 助手同样可用）
- **附件**：图片 + 文件附件，行内「图 N」「文 N」徽标打开详情抽屉；详情图片支持灯箱全屏与左右切换
- **日历视图**（v0.9.0）：月 / 周 / 日三视图，周视图带时间轴与任务块状态点，月视图按天显示负荷角标，切换时带加载蒙层
- **本地备份**（v0.9.0）：每日自动备份 + 手动立即备份，滚动保留最近 N 份；备份落在数据目录 `backups/`，换机或误删可直接取回
- **数据目录可配置**（v0.9.0）：设置里换数据根目录（库 / 图片 / 文件 / 笔记 / 技能一起搬），`VACUUM INTO` 快照 + 旁路拷贝，原位置保留可回退
- **外观自定义**（v0.9.0）：除主题外可选界面字体与字号，立即生效并记住
- **仪表盘**：按状态 / 优先级 / 自定义字段等维度统计，柱状图呈现
- **移动端扫码访问**（2026-12-10）：设置页出二维码，同一 Wi-Fi 下手机浏览器查看与更新待办（清单/新建含语音听写/详情编辑/动态）；令牌与端口配对持久化，重启后地址不变、扫码一次长期可用，怀疑泄露可一键重新生成令牌（旧地址立即失效）
- **移动端 AI 聊天**（2026-12-29）：移动页底部导航切到「AI」，手机也能用内置 AI 助手——与桌面同一份 agent 引擎与工具定义（SSE 流式回传增量、工具调用真实读写待办），会话与桌面聊天面板互通
- **应用内更新**（v0.7.0）：设置 → 关于 显示当前版本、一键检查新版本（默认 CNB 镜像，失败自动回落 GitHub Releases）；Windows 下载 zip 自动替换本体并重启（数据不动），启动每日静默检查有新版 toast 提醒；macOS / Linux 引导到下载页
- **内置 AI 助手**（v0.7.0，v0.8.0 增强）：设置 → AI 模型 配 OpenAI 兼容 / Anthropic / Gemini 任一协议，侧板对话可直接读写待办（多轮工具调用，与 MCP 同一份 30 工具定义）；支持用户人设与自定义字段上下文。v0.8.0 增强：联网搜索（Bing 免 key 抓取 / Tavily API 可切）、用户技能（`skills` 目录一个 `.md` 一条提示词包，设置页开关）、消息时间与生成/执行耗时展示、抽屉 / 左右分栏 / 全屏三布局。v0.9.0 增强：多会话并发（侧栏显示每个会话的运行状态）与回复未读徽标、聊天附件（图片走多模态、文本内联正文、其它文件给落盘路径由 `run_command` 按需读）、`run_command` 可执行本机命令（超时杀进程树、输出 64KB 截断、GBK 自动转码）、系统通知提醒助手新回复
- **设置**：左下角入口；外观主题（跟随系统 / 浅色 / 深色，立即生效并记住），
  以及 MCP 接入介绍（可执行文件路径与客户端配置 JSON 一键复制、接入步骤、工具一览）
- **体验细节**：主题可在设置页选择跟随系统 / 浅色 / 深色、批量与删除操作二次确认、单实例锁 + 托盘常驻

### MCP（30 个工具，服务器名 `todo`）

| 分组 | 工具 |
|---|---|
| 任务（9） | `create_task` `list_tasks` `update_task` `start_task` `complete_task` `reopen_task` `archive_task` `unarchive_task` `remove_task` |
| 自定义字段（4） | `create_field` `list_fields` `update_field` `remove_field` |
| 附件（5） | `attach_image` `remove_image` `attach_file` `attach_file_ref` `remove_file` |
| 协作（3，v0.3.0） | `add_comment` `list_comments` `get_stats` |
| 批量（3，v0.5.0） | `batch_create` `batch_update` `batch_complete` |
| 笔记（6，2026-12-17） | `create_note` `list_notes` `get_note` `update_note` `remove_note` `search_notes` |

支持筛选（任意字段条件 AND）、排序、分组、分页；自定义字段值按类型编码（文本=字符串、数字=数值、日期=RFC3339、单选=字符串、多选=字符串数组）。

**任务状态三态（v0.6.0）**：`0=待开始`（新建默认）、`1=进行中`（点开始或 agent 经 `start_task` 认领后）、`2=已完成`（`complete_task`）。`reopen_task` 撤销完成回到待开始。已完成任务不显示删除线。

**MCP 协议增强（v0.9.0）**：30 个工具都带 `readOnly` / `destructive` 等注解（客户端可据此做权限提示），另附 1 个协作 prompt 与只读资源（任务概览），客户端可在提示词与资源面板里直接用。

**AI 协作回路（v0.3.0）**：AI 经 `add_comment` 把进度/结论/阻塞原因写成任务动态，GUI 详情抽屉的时间线约 2 秒内自动出现，人可以在抽屉里回评；`get_stats` 直接拿仪表盘口径的概览（总数/进行中/逾期/今天到期/优先级分布），不必全量拉列表。行内「评 N」徽标打开抽屉——没有附件的任务由此也有入口。

## 快速开始

### 安装

从 [GitHub Releases](https://github.com/linCoder96/todo-mcp/releases)（国内镜像 [CNB Releases](https://cnb.cool/progowner/todo-mcp/-/releases)）下载对应平台的安装包（推 `v*` tag 自动出三端包）：

| 平台 | 安装包 | 说明 |
|---|---|---|
| Windows | `todo-mcp-<版本>-windows-<amd64\|arm64>.zip`（内含单 exe） | Windows 10 及以上；需系统 WebView2 运行时（Win11/新版 Win10 已内置） |
| macOS | `todo-mcp-<版本>-darwin-<amd64\|arm64>.zip`（内含单 exe） | macOS 12 及以上；未签名，首次打开右键「打开」 |
| Linux | `todo-mcp-<版本>-linux-<amd64\|arm64>.tar.gz`（内含单 exe） | 需系统 WebKitGTK 运行库 |

### 源码构建

```sh
git clone https://github.com/linCoder96/todo-mcp.git && cd todo-mcp
go build -tags desktop,production -trimpath -ldflags "-s -w -H=windowsgui" -o todo-mcp.exe .
```

产物为单 exe（约 18 MB，内嵌 web 前端）。Mac/Linux 交叉编译时去掉 `-H=windowsgui`；GUI 使用系统 WebView（Windows=WebView2 / macOS=WKWebView / Linux=WebKitGTK），无需 cgo。前端源码在 `frontend/`，产物 `app/guiweb/dist` 不入库（已 gitignore）：改前端后先 `cd frontend && npm run build` 再 `go build`；Release 流水线打包前现构前端，所以仅从源码编译 CLI/MCP 用法才需要 Node。

### 用 GUI

双击（Windows）/ 打开 `todo-mcp.app`（macOS）/ 运行 `todo-mcp`（Linux）即可，首次启动自动建库建表。数据目录（数据库、附件、归档文档）：

| 平台 | 数据目录 |
|---|---|
| Windows | `%APPDATA%\todo-mcp\` |
| macOS | `~/Library/Application Support/todo-mcp/` |
| Linux | `~/.config/todo-mcp/` |

数据位置可在 GUI 设置页「存储」分区改成任意本地目录（数据库、图片、文件、归档文档、AI 技能一起搬迁；指针写入默认目录的 `location.json`，原位置数据保留）。

### 接入 AI 客户端

以 Claude Desktop 为例，编辑配置文件（不存在则新建）：

| 平台 | 配置文件路径 |
|---|---|
| Windows | `%APPDATA%\Claude\claude_desktop_config.json`（JSON 里路径反斜杠写成 `\\`） |
| macOS | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Linux | `~/.config/Claude/claude_desktop_config.json` |

```json
{
  "mcpServers": {
    "todo": {
      "command": "D:\\apps\\todo-mcp\\todo-mcp.exe",
      "args": ["--mcp"]
    }
  }
}
```

重启客户端后即可让 AI 调用 `todo` 的 30 个工具。**ZCode / Cursor / Windsurf / MCP Inspector 的完整配置、部署后验证（含零依赖命令行冒烟测试）见 [docs/mcp.md](docs/mcp.md)**。

> 小技巧：给 MCP 配 `"env"` 重定向数据目录可让它操作隔离的测试库，与 GUI 的真实库互不干扰：Windows 用 `{"APPDATA": "D:\\tmp\\todo-test"}`，Linux 用 `{"XDG_CONFIG_HOME": "/tmp/todo-test"}`，macOS 用 `{"HOME": "/tmp/todo-test"}`。

## 开发

| 命令 | 作用 |
|---|---|
| `cd frontend && npm run dev` | 前端热重载开发（Vite；数据在 wails 环境外不启动） |
| `go test ./... -count=1 -p 1` | 全部 Go 测试（store/mcp/service 回路；-p 1 防 Windows 并行 OOM） |
| `go vet ./...` | Go 静态检查 |
| `cd frontend && npm run build` | 重建 web 前端产物（vue-tsc 类型检查 + vite build → `app/guiweb/dist`） |
| `cd frontend && npm run test` | 前端单测（vitest：时间口径/编解码/日历分桶/仪表盘统计） |

测试约定：Go 侧 store/mcp 是不变层、语义测试必须全绿；guiweb 走临时库（`store.OpenAt`）验证 service 回路；前端纯逻辑（时间口径/字段编解码/日历分桶/仪表盘统计）有 vitest 覆盖。详见各包 `_test.go` 与 `frontend/src/__tests__/`。

### 项目结构

```
├── main.go          # 进程入口：按 --mcp 参数分发到 MCP 或 GUI（web）模式
├── app/
│   ├── guiweb/      # Wails v3 壳 + store 绑定 + /attachment 路由 + 2 秒外部写同步
│   ├── mcp/         # MCP 服务器（stdio JSON-RPC，30 个工具的 schema 与分发）
│   └── store/       # SQLite 仓储层（GUI 与 MCP 共用同一套语义）
├── frontend/        # Vue 3 + Vite + TS web 前端（src/wailsjs 为生成的 bindings）
│   └── src/         # App.vue / 组件 / format/query/calendar/dashboard 纯逻辑 + 单测
├── docs/mcp.md      # MCP 模式安装与部署教程（配置、验证、排障、卸载）
└── assets/          # 应用图标
```

## 说明

- 三端分发，全平台 amd64+arm64 双架构：Windows（Win10+，需系统 WebView2）、macOS（12+，未签名，首启右键「打开」，需 WKWebView）、Linux（需 WebKitGTK）。
- 发布：推 `v*` tag 由 GitHub Actions 自动出全平台包并挂 Release（`.github/workflows/release.yml`）。
- MCP 通信协议为 stdio 换行分隔 JSON-RPC；参数校验失败返回 `-32602`，业务失败返回 `isError=true` 的中文原因。
- 仓库暂未附加开源许可证，默认保留所有权利。
