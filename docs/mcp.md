# todo-mcp 的 MCP 模式:安装与部署教程

todo-mcp 是一个**单 exe 双模式**的跨平台桌面应用(Windows / macOS / Linux):

| 启动方式 | 模式 | 说明 |
|---|---|---|
| `todo-mcp.exe` | GUI | 窗口 + 托盘常驻的待办客户端 |
| `todo-mcp.exe --mcp` | MCP | stdio MCP 服务器,供 AI 客户端(Agent)调用 |

两种模式**读写同一个数据库**(各平台数据目录下的 `todo.db`,SQLite WAL,路径见第 5 节):GUI 里看到的任务,AI 客户端也能查到;AI 建的任务,约 2 秒内自动出现在 GUI 窗口里。这就是本应用的核心用法——让 AI 与你操作同一份待办数据。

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

- MCP 服务器名:`todo`,版本 `v0.9.4`,传输为 stdio(换行分隔的 JSON-RPC)。
- stdout 是协议通道,**日志一律走 stderr**(`[todo-mcp]` 前缀),排错时在客户端的日志里找。
- MCP 进程的生命周期由宿主客户端管理:启动、重启、stdin 关闭(EOF)即退出。
- 单实例锁只作用于 GUI 模式;MCP 是独立进程,**可与 GUI 同时运行**(这正是设计场景)。

---

## 1. 安装

### 1.1 获取可执行文件

**方式 A:从 GitHub Releases 下载**(推 `v*` tag 自动发布三端包):

| 平台 | 产物 |
|---|---|
| Windows | `todo-mcp-<版本>-windows-<amd64\|arm64>-setup.exe`(NSIS)或 `.zip` |
| macOS | `todo-mcp-<版本>-darwin-arm64.dmg` / `-amd64.dmg`(或 `.zip`) |
| Linux | `todo-mcp-<版本>-linux-<amd64\|arm64>.tar.gz`(带安装脚本)或 `todo-mcp_<版本>_<amd64\|arm64>.deb`(deb 为下划线命名) |

**方式 B:从源码构建**:

```sh
git clone <本仓库> && cd spaceXXXL
viva build --target windows --arch amd64   # --target 可换 darwin / linux
# 产物:build/todo-mcp(.exe)
```

没有 `viva` 命令时,普通 `go build -o build/todo-mcp .` 也可产出功能等价的可执行文件(macOS GUI 走 Cocoa/cgo,请在 Mac 上构建)。

**方式 C:直接使用仓库里的 `build/todo-mcp`**(刚构建好的;Windows 下为 `build/todo-mcp.exe`)。

### 1.2 放到稳定目录(推荐)

MCP 客户端的配置要写 exe 的**绝对路径**,所以建议把它放到一个不随仓库变动的位置,例如:

```text
D:\apps\todo-mcp\todo-mcp.exe
```

这样以后重新构建时,把新 exe 覆盖过去即可,**客户端配置永远不用改**(升级 = 替换 exe,GUI 与 MCP 两模式同版本)。

### 1.3 前置条件

- Windows 10+ / macOS 12+ / Linux(amd64/arm64;需系统 XCB/Pango/Cairo 库,Debian 系发行版可直接装 .deb)。
- MCP 客户端一个:Claude Desktop、ZCode、Cursor、Windsurf 等任意支持 stdio MCP 的客户端。
- Node.js(可选,仅在用 MCP Inspector 预检时需要)。

---

## 2. 部署到客户端

以下配置里的 exe 路径按你的实际安装位置替换。JSON 里 Windows 路径的反斜杠必须写成 `\\`(或用正斜杠 `/`)。

### 2.1 Claude Desktop

编辑 Claude Desktop 配置文件(不存在则新建):

| 平台 | 配置文件路径 |
|---|---|
| Windows | `%APPDATA%\Claude\claude_desktop_config.json` |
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

保存后**完全退出并重启** Claude Desktop(托盘右键退出,不是关窗口),左下角工具图标里应出现 `todo` 及其工具列表。

### 2.2 ZCode

ZCode 的 MCP 配置有两个作用域,都用 `mcp.servers` 字段:

- **用户级**(所有工作区可用):`~/.zcode/cli/config.json`,Windows 上即 `C:\Users\<你>\.zcode\cli\config.json`
- **工作区级**(只在本项目可用,可随仓库共享):`<repo>/.zcode/config.json`

```json
{
  "mcp": {
    "servers": {
      "todo": {
        "type": "stdio",
        "command": "D:/apps/todo-mcp/todo-mcp.exe",
        "args": ["--mcp"]
      }
    }
  }
}
```

ZCode 配置的几个硬规则:

1. **`command` 必须是字符串,其余参数进 `args` 数组**。不要写 OpenCode 风格的 `"command": ["...", "--mcp"]`,那会让设置页崩溃或服务器被静默丢弃。
2. **字段名严格**:`env`(环境变量)、`enabled`、`timeoutMs`;出现未知字段整条服务器配置会被丢弃。
3. **不展开 `${...}` 模板变量**,必须写绝对路径。
4. 改完后重启会话,在 **设置 → MCP** 页确认 `todo` 显示为已连接;失败时错误信息直接显示在该条目上。

### 2.3 其它 stdio 客户端(Cursor / Windsurf / 通用)

绝大多数客户端用的 JSON 形状与 Claude Desktop 相同(`mcpServers` 键 + `command`/`args`):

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

具体配置文件位置参考对应客户端的文档;只要支持「stdio + command」就一定能接。

---

## 3. 部署后验证

### 3.1 看工具列表

任一客户端里让 AI 调用 `list_tasks`,或直接看客户端的 MCP 工具面板,应看到 **30 个工具**(见第 4 节清单)。

### 3.2 MCP Inspector 预检(不依赖任何客户端)

```sh
npx @modelcontextprotocol/inspector
```

浏览器打开 Inspector 后:Transport 选 **STDIO**,Command 填 exe 完整路径,Arguments 填 `--mcp`,点 Connect。`tools/list` 应返回 30 个工具;随便 `tools/call` 一条 `create_task` 即可验证写入(注意:默认连的是真实库,测完删掉测试任务)。

### 3.3 命令行冒烟测试(零依赖)

对 exe 直接说 JSON-RPC(Git Bash / WSL):

```sh
{ printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"smoke","version":"0"}}}'
  sleep 1
  printf '%s\n' '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
  sleep 1
} | "D:/apps/todo-mcp/todo-mcp.exe" --mcp
```

> 中间的 `sleep` 是必要的:stdin 立刻 EOF 会让服务器在处理完输入前就退出。真实客户端保持连接打开,不受此影响。

预期输出(节选,已实测):

```json
{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"logging":{},"tools":{"listChanged":true}},"protocolVersion":"2025-03-26","serverInfo":{"name":"todo","version":"v0.9.4"}}}
{"jsonrpc":"2.0","id":2,"result":{...,"tools":[{"name":"archive_task",...}, {"name":"create_task",...}, ...]}}
```

---

## 4. 工具清单(30 个)

### 任务(9 个)

| 工具 | 用途 |
|---|---|
| `create_task` | 创建任务:`title` 必填;`description`、`priority`(0 无 / 1 低 / 2 中 / 3 高)、`due_at`(RFC3339)、`recurrence`(周期规则,5 段 cron「分 时 日 月 周」,如 `0 9 * * 1-5`)、`run_at`(单次执行时刻,RFC3339;到点由 GUI 调起 AI 助手会话执行,与 `recurrence` 互斥)、自定义字段 `values` 可选。**新建默认状态为待开始(0)**。`parent_id` 可选(2026-12-11 父子任务):挂为该任务的子任务——单层口径,父必须是顶层任务且未完成、未归档,否则报错 |
| `list_tasks` | 查询:状态/归档筛选、`filter`(任意字段条件,≤10 条 AND)、`sort`(≤3 键)、`group_by`(分组);分页 `limit`(≤200)/`offset`。`parent_id`(2026-12-11 父子任务):传任务 id=只取其直接子任务;传 `"null"`=只取顶层任务;缺省=不过滤。任务出参含 `parent_id`(null=顶层)、`recurrence`(null=未定时)、`run_at`/`run_fired_at`(单次执行时刻与触发时刻,null=非单次/未触发) |
| `update_task` | 部分更新:只改出现的字段;`description`/`due_at`/`recurrence`/`run_at` 传 `null` 表示清空(`recurrence` 亦可传空串清空)。改 `run_at` 的值会重置已触发标记,允许重新触发。`parent_id`(2026-12-11 父子任务):任务 id=换父;`null`=回到顶层;自身已有子任务时不能换父(会形成三层) |
| `start_task` | 把待开始任务标记为进行中(status=1);agent 认领/开始处理时调用。已完成的任务不能直接开始 |
| `complete_task` | 标记完成(status=2,记 `completed_at`)。**父任务存在未完成子任务时拒绝**,错误信息列出未完成子任务标题(2026-12-11 拒绝式语义) |
| `reopen_task` | 撤销完成:回到待开始(status=0),`completed_at` 置空;已归档任务一并退出归档(幂等) |
| `archive_task` | 归档一条**已完成**的任务(进已归档视图;幂等)。归档父任务时子任务级联归档,取消归档对称级联还原(2026-12-11) |
| `unarchive_task` | 取消归档 |
| `remove_task` | 物理删除,不可恢复。删除父任务时**级联物理删除全部子任务**(含各子附件与动态),出参 `removed_subtasks` 报告级联数量(2026-12-11) |

> 任务状态三态:`0=待开始`(新建默认)、`1=进行中`(点开始或 agent 更新后)、`2=已完成`。
> `list_tasks` 的 `status` 参数按此取值;`filter` 里 `status` 字段同理。
> **父子任务(2026-12-11)**:单层(最深两层),父任务完成后不能再挂子任务;「父完成需子全部完成」为拒绝式语义;删除/归档父子级联。AI 编排推荐:先建父任务,再逐个 `create_task(parent_id=父id)` 挂子任务,子全部 `complete_task` 后收口完成父任务。

### 自定义字段(4 个)

| 工具 | 用途 |
|---|---|
| `create_field` | 创建自定义字段(文本/数字/日期/单选/多选;类型创建后不可变) |
| `list_fields` | 列出全部字段(内置 + 自定义;内置字段 `builtin=true` 不可删改) |
| `update_field` | 改名/改选项/改位置 |
| `remove_field` | 删除自定义字段(级联删除其全部值) |

自定义字段值在任务的 `values` 里传:**键 = 字段名**,值按类型(文本=string、数字=number、日期=RFC3339、单选=string、多选=string 数组);传 `null` 清空该字段值。

### 附件(5 个)

| 工具 | 用途 |
|---|---|
| `attach_image` | 添加图片附件(文件拷贝进应用数据目录,与源文件解耦) |
| `remove_image` | 删除图片附件(元数据与文件一并删除) |
| `attach_file` | 添加文件附件(拷贝进应用数据目录) |
| `attach_file_ref` | 只记录源文件路径,不拷贝;**源文件须存在** |
| `remove_file` | 删除文件附件(copy 连文件删;ref 不碰源文件) |

图片与文件附件在 GUI 里通过任务行上的「图 N」「文 N」徽标打开详情抽屉查看。

### 协作(3 个,v0.3.0)

| 工具 | 用途 |
|---|---|
| `add_comment` | 为任务追加一条动态:`id`、`body`(≤2000 字符)必填,`author`(≤100 字符,缺省 `AI`)可选。进度、结论、阻塞原因都写这里——GUI 详情抽屉的时间线约 2 秒内自动出现 |
| `list_comments` | 按创建先后返回任务的全部动态(AI 回报与人的评论,升序);任务不存在报「未找到任务」 |
| `get_stats` | 任务概览统计(无参数):`total`/`active`/`completed`/`overdue`/`due_today`/`archived`/`by_priority`(none/low/medium/high);未归档为总口径,与 GUI 仪表盘一致 |

典型回路:worker 领到任务后干一段就 `add_comment` 汇报一次进度,卡住时写明原因(人会在抽屉时间线里看到);收尾前 `get_stats` 看逾期/今天到期,决定下一步先做哪条。

### 批量(3 个,v0.5.0)

| 工具 | 用途 |
|---|---|
| `batch_create` | 一次创建多条任务(1~100 条):`tasks` 数组,每项同 `create_task` 入参(含 `recurrence`/`run_at`)。**每条独立成败**,结果按入参顺序逐条回显 `ok`/`id`/`task` 或 `error` |
| `batch_update` | 把同一份更新应用到多个任务(1~200 个):`ids` 数组 + 同 `update_task` 的字段(含 `run_at`)。每条独立成败 |
| `batch_complete` | 把多个任务标记为已完成(1~200 个):`ids` 数组。每条独立成败 |

批量工具省去 AI 逐条调用的往返。批量**语义在 MCP 层编排**(循环调用既有 store 方法),不新增 store 行为;单条失败降级为该条 `error`、不打断整批。批量建任务时,物理顺序与 `tasks` 数组顺序一致。

### 笔记(6 个,2026-12-17)

| 工具 | 用途 |
|---|---|
| `create_note` | 新建笔记:`name`(不含 `.md`,自动补后缀)必填;`folder`(相对路径,空=根目录)、`content`(Markdown 正文)可选。已存在同名报错 |
| `list_notes` | 返回笔记目录树:`folders`(含空文件夹,`/` 分隔相对路径) + `notes`(每条含 `folder`/`name`/`size`/`modTime`);跳过 `.` 开头目录与根下 `assets/` |
| `get_note` | 读取一篇笔记:`name`(必填)、`folder` 可选;返回 `folder`/`name`/`content`(UTF-8 或 GBK 解码) |
| `update_note` | 部分更新:`name` 必填;`content` 缺席不改、给值整篇覆盖;`new_name` 改名;`new_folder` 移动目录(`""`=移回根目录) |
| `remove_note` | 删除笔记(移入笔记目录下 `.trash/`,不物理删除);出参 `folder`/`name` |
| `search_notes` | 全文检索:`query` 必填,不区分大小写匹配笔记名与正文,返回 `{"notes":[NoteEntry]}` |

笔记是真实 `.md` 文件,默认存 `<数据目录>/notes/`,可在 GUI 设置页「存储」分区改到任意本地目录(如 `D:\md`;与 DBX 的 AI.MD 插件可共用同一目录,不触碰其 `.mdnotes/` 索引)。笔记不与任务关联,移动端页面不提供笔记。

### 工具注解(v0.9.4)

工具定义附带 MCP 标准注解(annotations),供支持的客户端做调用前确认与展示:

- **只读提示**(`readOnlyHint=true`):`list_tasks` / `list_comments` / `list_fields` / `get_stats` / `list_notes` / `get_note` / `search_notes`
- **破坏性提示**(`destructiveHint=true`):`remove_task` / `remove_field` / `remove_image` / `remove_file`——物理删除不可恢复,`remove_task` 还会级联删子任务;客户端应在执行前向用户确认

其余工具(创建/更新/开始/完成/附件/批量/笔记写入)不带注解,保持中性——`remove_note` 移入 `.trash/` 可恢复,不算破坏性。注解只是提示,不改变任何工具的参数与行为;不支持注解的客户端完全无感。

> **GUI 内置 AI 的权限闸门(2026-12-30)**:GUI 内置 AI 助手在调用上述任何工具前,按设置页「工具权限」的三态策略(允许/需确认/禁止)准入——默认只读工具允许、普通写需确认、删除/批量/`run_command` 禁止;策略可在设置页按工具覆盖。该闸门只作用于 GUI 内置 AI;**stdio 模式给外部 AI 客户端的工具调用暂不受此闸门约束**(后续版本接入)。因此本文件描述的 stdio 工具行为与清单不受影响。

### 协作 prompt 与只读资源(v0.9.4)

除 30 个工具外,server 另注册 **1 个 prompt** 与 **1 个只读资源**(不计入工具数):

- **prompt `collaboration-loop`**(协作回路指引):`prompts/get` 取回一条用户角色消息,引导 AI 概览(`get_stats`)→ 认领(`start_task`)→ 记进度(`add_comment`)→ 交回(`complete_task`),并强调删除前确认、先查再答。客户端 `prompts/list` 可见。
- **resource `todo://overview`**(任务概览):`resources/read` 返回 JSON,与 `get_stats` 出参同口径(`total`/`active`/`completed`/`overdue`/`due_today`/`archived`/`by_priority`)。客户端零配置即可读取任务全貌。

---

## 5. 运行机制与数据

- **数据位置**(按平台,`os.UserConfigDir()` 语义):

| 平台 | 数据目录 |
|---|---|
| Windows | `%APPDATA%\todo-mcp\` |
| macOS | `~/Library/Application Support/todo-mcp/` |
| Linux | `~/.config/todo-mcp/` |

数据库为 `todo.db`(SQLite),附件在同级 `images/`、`files/`、`docs/` 目录;首次启动自动建库建表。
- **自定义数据位置**(2026-12-14):GUI 设置页「存储」分区可把数据根目录改到任意本地目录(数据库、图片、文件、归档文档、AI 技能一起搬迁)。指针固定写在默认目录的 `location.json` 里;搬家采用「快照 + 拷贝」,原位置数据保留。切换后 GUI 自动重启;MCP 进程需重启 AI 客户端(或重新加载 MCP 服务)后才会读到新位置。
- **并发安全**:数据库以 WAL 模式打开(busy_timeout=5000ms),GUI 与 MCP 两进程同时读写安全;GUI 每 2 秒探测外部写入并自动刷新,因此 **AI 建的任务约 2 秒内出现在 GUI**;GUI 的改动对 AI 的下一次调用即时可见。
- **想给 MCP 一个隔离的测试库**:在服务器配置里加环境变量重定向数据目录即可,例如 ZCode 里 Windows 配 `"env": {"APPDATA": "D:\\tmp\\todo-test"}`、Linux 配 `"env": {"XDG_CONFIG_HOME": "/tmp/todo-test"}`,库落在测试目录下的 `todo-mcp/todo.db`;macOS 配 `"env": {"HOME": "/tmp/todo-test"}`,库落在测试目录下的 `Library/Application Support/todo-mcp/todo.db`(`os.UserConfigDir()` 在 macOS 固定取 `$HOME/Library/Application Support`)。与 GUI 的库互不干扰。同一客户端配多个不同名的服务器条目即可同时连真实库与测试库。
- **升级**:重新 `viva build` 后用新 exe 覆盖安装目录里的旧文件;客户端配置不用动。GUI 与 MCP 版本永远一致(同一个 exe)。
- **出错表现**:参数校验失败返回 JSON-RPC `invalid_params`(-32602);业务失败(如 id 不存在)返回 `isError=true` 的工具结果,`message` 为中文原因。

---

## 6. 故障排查

| 症状 | 原因与处理 |
|---|---|
| 客户端里 `todo` 显示 failed: `spawn ... ENOENT` | `command` 路径不对。用绝对路径;JSON 里反斜杠要转义成 `\\`,或改用 `/` |
| 配置了但服务器列表里根本没有 `todo` | JSON 语法错误,或字段名不合法(ZCode 严格 schema,未知字段整条丢弃)。校验 JSON;`command` 必须是字符串 |
| 连接超时 | 正常启动远小于 30 秒;若发生,检查 exe 是否被杀毒软件拦截,或在配置里加 `timeoutMs` 放宽 |
| MCP 建了任务,GUI 里看不到 | GUI 在后台每 2 秒同步,等 2 秒或点一下窗口触发聚焦刷新;确认两个进程连的是同一个数据目录(没有配 env 重定向) |
| 想看服务端日志 | 日志在 stderr,到客户端的 MCP 日志里搜 `[todo-mcp]`;或直接在终端跑第 3.3 节的冒烟命令 |
| `打开数据库失败` | 数据目录下的 `todo.db` 被占用或损坏;确认没有旧的 MCP 进程残留;必要时关掉所有 todo-mcp 进程后重启客户端 |
| GUI 双击打不开,但 MCP 正常 | GUI 模式有单实例锁(已有实例常驻托盘);看托盘,或结束既有 `todo-mcp.exe` 进程后再开 |

---

## 7. 卸载

1. 在 MCP 客户端配置里删除 `todo` 服务器条目。
2. 删除安装目录(如 `D:\apps\todo-mcp\`)。
3. 想连数据一起清掉,再删数据目录(见第 5 节表格;数据库、附件、归档知识文档都在里面,删前先备份)。
