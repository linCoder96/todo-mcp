# todo-mcp

单 exe 双模式桌面待办应用：**GUI（Wails v3 + 系统 WebView，Vue 3 web 前端）+ MCP（stdio，30 个工具）**，共享同一份 SQLite。本文件是开发速查；改代码前先读。

```sh
go build -tags desktop,production -trimpath -ldflags "-s -w -H=windowsgui" -o todo-mcp.exe .   # Windows 正式构建
go generate .             # 重新生成 Windows 图标/版本资源 rsrc_windows_{amd64,arm64}.syso（需 go-winres）
go test ./... -p 1        # 全量 Go 测试（-p 1：Windows 并行编译会 OOM）
cd frontend && npm run build   # 前端（vue-tsc 类型检查 + vite build → app/guiweb/dist）
cd frontend && npm run test    # 前端单测（vitest）
```

前端产物**不入库**：`app/guiweb/dist` 已 gitignore（仅 `.gitkeep` 占位满足 `go:embed all:dist`），CI release 打包前现构前端（release.yml）。改前端源码后须先 `cd frontend && npm run build` 再 `go build` / 运行 GUI，否则 GUI 白屏；dist 不再提交。

Windows 图标**入库**：`rsrc_windows_amd64.syso` / `rsrc_windows_arm64.syso`（go-winres 由 `assets/icon.png` 生成，`.` 包目录下，go build 按 GOOS/GOARCH 自动链接，CI 交叉编译同样生效）。缺它们 exe 无图标资源——桌面/开始菜单快捷方式只显示系统默认窗口图标（2026-12-22 修）。改图标或发新 tag（syso 内含 file-version，取自 `git describe --tags`）后跑 `go generate .` 重新生成并提交。

## 架构与红线

- **app/store（不变层）**：SQLite 仓储、schema 迁移、查询语义。GUI 与 MCP 共用，改语义=改双端协议，慎之又慎。v12 起 `tasks.parent_id`（2026-12-11 父子任务）：**单层口径**（父须顶层且未完成未归档、带子任务不能再挂父）、完成拒绝式（父有未完成子时 `Complete` 拒绝）、删除/归档/取消归档级联——全部收口在 `parent.go`，勿在其它层重实现。数据根目录可配置（2026-12-14 `storage.go`）：默认 `%APPDATA%\todo-mcp`，指针 `location.json` 固定放默认目录；`DataDir()` 解析指针，GUI/MCP 一致；搬家=`VACUUM INTO` 快照 + 旁路目录拷贝，原位置保留。
- **app/mcp（不变层）**：30 个工具的 MCP 协议与语义（任务 9 + 字段 4 + 文件 3 + 图片 2 + 动态 3 + 批量 3 + 笔记 6），docs/mcp.md 是对外文档。父子通路：create/update_task 带 `parent_id`、list_tasks 按 `parent_id`（`"null"`=仅顶层）筛选、remove_task 出参 `removed_subtasks` 报级联数。
- **app/ai（2026-12-10，GUI 内置 AI）**：模型接入层——OpenAI 兼容 / Anthropic / Gemini 三协议的流式适配（`Provider` 接口 + 自解析 SSE，零新依赖），统一消息模型 `Message/ToolCall/StreamDelta`（`Message.Images` 是 user 消息的多模态图片输入，2026-12-15；三适配器转 image_url / image 块 / inlineData part）；聊天附件（2026-12-15 v18 `ai_messages.attachments_json`，存取收口在 store `ai_attachment.go`：文件落 `<数据目录>/chat/<session_id>/`，删会话级联清理；图片≤10MiB 走多模态、文本附件内联正文（单文件 40k 字符、GBK 兜底解码）、其余二进制给落盘路径由 `run_command` 按需读；请求构造与历史回放共用 guiweb `aiUserMessageFrom`）；联网搜索后端（2026-12-12 `search.go`：Bing 中文页抓取免 key / Tavily API，`SearchProvider` 接口按 `ai_config.search_provider` 装配）；用户技能（2026-12-12 `skills.go`：数据目录 `skills/` 下一个 `.md` 文件，或一个含 `SKILL.md` 的目录技能包（2026-12-15，与 agent 技能包同布局；有 frontmatter 时取 `name`/`description` 作标题/预览、正文剥离 frontmatter；包内兄弟文件只内联「绝对路径清单」，正文不注入——助手需要时用 `run_command` 按路径读，避免每回合把整包塞进上下文）即一条技能，`skills.json` 记禁用清单，引擎每回合现读注入 system，纯文件零 schema）；可执行命令（2026-12-14 `command.go`：`run_command` 工具按 `ai_config.run_command_enabled` 开关叠加，无白名单——用户拍板，工程底线=超时杀死/输出 64KB 截断/`SysProcAttr.CmdLine` 直传防引号转坏/输出 GBK→UTF-8 解码归一——cmd 对管道恒 GBK，chcp 无效实测）。store v11 配套 `ai_config`（单行）/`ai_sessions`/`ai_messages` 三表。引擎在 `guiweb/ai.go`：多轮 function calling 循环**进程内直调 `mcp.BuildToolDefs` 的同一份 30 工具定义（MCP 自洽）**，配置了搜索源时叠加 GUI 专属 `web_search` 工具（不进 MCP 口径），流式与工具事件 `ai:delta / ai:tool / ai:done / ai:error` 推前端（`src/chat.ts` + `ChatPanel.vue` 侧板，marked+dompurify 渲染；附件交互=粘贴/📎 选择器/拖放 `chat-dropzone`，回放走 `/chat-attachment/` 路由）；全局单回合生成、取消/删会话联动、工具结果截断回喂、上下文快照与裁剪（60 条预算）。红线：app/ai 不 import wails、无包级 init 副作用，仅 GUI 分支装配，MCP 模式不启动 AI。
- **app/mobile（2026-12-10）**：移动端扫码访问的局域网 HTTP 服务（Bearer 令牌 + 端口配对持久化：`mobile_config` 表 v10，重启 URL 稳定；`Server.StartWith/Regenerate`）。`/mobile` 出独立移动页（`frontend/mobile.html` 入口，纯 fetch 无 wails 依赖），`/api/*` 只做 store 转发（清单/新建/三态补丁/状态切换/动态/字段/统计/附件回放），`/assets/*` 透传嵌入 FS——**移动页引用的 JS/CSS 必须能从这个 mux 出去，否则手机白屏**（回归测试 TestMobileEndTimeToEnd）。移动端 AI 聊天（2026-12-29）：`/api/ai/sessions/*`（会话 CRUD + `send` 走 SSE 流式回传 ai:* 事件）经 `ChatEngine` 接口取生成能力——**由 guiweb 注入**（`guiweb/mobile_chat.go` 实现、`SetChatEngine`，与 `SetStaticHandler` 同模式），mobile 绝不 import guiweb；事件多播在 guiweb `aiSubscribe`/`aiBroadcast`（锁内注册/注销/发送，缓冲满丢帧不阻塞生成），移动端复用 `chat-logic.ts` 纯逻辑与 `markdown.ts`。由 guiweb `Run()` 启动，MCP 模式不启动；二维码/URL 经 `TaskService.MobileInfo()` 给设置页，`MobileRegenerate()` 换令牌（旧地址立即失效）。**手机扫码打不开先查两处**（2026-12-29）：①首选 IP 是否被虚拟网卡抢占——`lanIPs()` 必须用 `net.Interfaces()` 跳过 vEthernet/VMware/VirtualBox/docker 等虚拟网卡名并把默认路由出接口地址（UDP dial 8.8.8.8）置顶，本机 InterfaceAddrs 顺序里 Hyper-V 172.29.x 会排在 WLAN 10.x 前；②Windows 防火墙：WLAN 为「公用网络」时默认 BlockInbound，需管理员放行入站（按端口 + 按 exe 各一条规则）；本机 curl 自己 IP 返回 200 不代表手机可达。
- **app/guiweb**：Wails v3 壳。`service.go` 把 store 绑定给前端（一个 TaskService 全量 API）；`gui.go` 装配窗口、`/attachment` 与 `/chat-attachment` 附件流式路由、2 秒 data_version 外部写探测（`sync.go`，MCP 写入 GUI 约 2 秒可见，体验红线）；`AttachmentPath` 供路由读文件。
- **frontend/**：Vue 3 + Vite + TS。`src/state.ts` 中央状态；`src/query.ts / format.ts / calendar.ts / dashboard.ts` 是纯逻辑（vitest 覆盖）；`src/wailsjs/` 是生成的 bindings（`wails3 generate bindings -dir . -d frontend/src/wailsjs ./app/guiweb -ts -clean`，生成物入库）。
- **main.go**：`--mcp` 分发。红线：MCP 模式不得链接进 GUI 资源副作用（wails 包唯一 init 是 LockOSThread，实测安全）。

## 语义口径（勿重新发明）

- 筛选/排序/分组/搜索全部下推 `store.Query(ListQuery)`（FilterCond AND≤10 / SortKey / GroupBy / Search 标题备注 OR）；前端只拼参数，列表语义零重实现。
- 时间：存储 UTC epoch 毫秒；补丁三态（缺席=不动，显式 null=清空）；自定义字段值编解码见 `frontend/src/format.ts`（与 store 的 encodeCustomValue 同文案同口径）。
- `TaskService.Log(line)` 是前端异常上报通道（stderr），排障时看 Go 侧日志。

## 本机环境坑（实测）

- Go 模块代理：`GOPROXY=https://goproxy.cn,direct`（proxy.golang.org 超时）；npm 走 npmmirror（`frontend/.npmrc` 已固化）。
- GitHub git 通道（SSH/HTTPS）全断，但 api.github.com 正常：推代码走 Git Data API（blob→tree→commit→ref），能触发 Actions。
- `-H=windowsgui=true` 是错语法，正确是 `-H=windowsgui`；Windows 上 `go test` 记得 `-p 1`。

## 版本与变更记录

- `CHANGELOG.md` 只记**新增特性**与**重大修复**，小的缺陷修复/样式/重构不记录；发版提交时同步追加当版条目。
- 版本号改动点：`wails.yaml` `project.version`、README badge、`docs/mcp.md`（版本行/serverInfo/两个标题），`.syso` 由 `go generate .` 重生成（CI 无 generate 步骤）。

## 测试纪律

- store/mcp 既有测试必须全绿；guiweb 的 service 测试走临时库（`store.OpenAt`，别碰真实数据）。
- 前端逻辑改动补 vitest；交互验证用 CDP 冒烟（临时构建带 `--remote-debugging-port=9222` 的实例驱动 DOM 断言/截图，**调试端口绝不能进正式构建**，验证完 `git checkout` 还原）。
- 用户的真实数据在 %APPDATA%\todo-mcp（32 条任务的状态板，一条都不能动）；一切 GUI 测试用 APPDATA 环境变量重定向。
