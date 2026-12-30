package store

import (
	"database/sql"
	"fmt"
)

// v1 表结构与索引（design-viva.md §5.1 内嵌 DDL，以 user_version 为门闸）。
//
// 与文档逐字文本的唯一差异：原文本把“未完成不得有完成时间”的 CHECK 作为
// 表级约束夹在两列定义之间，SQLite 语法不接受（表级约束必须在所有列定义
// 之后）。这里把它改写为 completed_at 列的列级 CHECK，语义完全不变。
const schemaV1 = `
CREATE TABLE IF NOT EXISTS tasks (
    id           TEXT    NOT NULL PRIMARY KEY,        -- UUIDv7，字典序≈创建时间序，可作排序 tiebreak
    title        TEXT    NOT NULL,                    -- 1~500 字符（应用层校验）
    description  TEXT,                                -- NULL = 无描述
    priority     INTEGER NOT NULL DEFAULT 0
                 CHECK (priority IN (0, 1, 2, 3)),   -- 0=无 1=低 2=中 3=高
    due_at       INTEGER,                             -- UTC epoch 毫秒；NULL = 无到期
    status       INTEGER NOT NULL DEFAULT 0
                 CHECK (status IN (0, 1)),            -- 0=进行中 1=已完成
    completed_at INTEGER
                 CHECK (status = 1 OR completed_at IS NULL), -- 行级不变式
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_due_at ON tasks (due_at);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks (status);
`

// v2（2026-11-24，自定义字段）：fields 元数据表 + task_field_values 值表（EAV）。
//   - 外键不带 ON DELETE：本包未开 PRAGMA foreign_keys（单连接 + WAL 惯例），
//     级联删除由应用层在 Remove / RemoveField 事务内显式执行，避免惰性约束误导。
//   - options 存 JSON 数组文本；multi_select 的 text_value 也存 JSON 数组文本。
//   - 唯一索引 uq_fields_name：字段名全局唯一（应用层先查后插给友好中文错误，
//     索引兜底并发重复）。
const schemaV2 = `
CREATE TABLE IF NOT EXISTS fields (
    id         TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7
    name       TEXT    NOT NULL,               -- 1~50 字符（应用层校验）
    type       TEXT    NOT NULL
               CHECK (type IN ('text', 'single_select', 'multi_select', 'number', 'date')),
    display    TEXT    NOT NULL DEFAULT 'plain'
               CHECK (display IN ('plain', 'percent', 'currency', 'progress')),
    options    TEXT,                           -- 选择类 JSON 数组；其它类型 NULL
    position   INTEGER NOT NULL DEFAULT 0,     -- 显示顺序，小在前
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_fields_name ON fields (name);
CREATE INDEX IF NOT EXISTS idx_fields_position ON fields (position);

CREATE TABLE IF NOT EXISTS task_field_values (
    task_id    TEXT NOT NULL,
    field_id   TEXT NOT NULL,
    text_value TEXT,                           -- text/single_select/multi_select(JSON 数组)
    num_value  REAL,                           -- number 原值；date 为 epoch 毫秒
    PRIMARY KEY (task_id, field_id)
);
CREATE INDEX IF NOT EXISTS idx_tfv_field_text ON task_field_values (field_id, text_value);
CREATE INDEX IF NOT EXISTS idx_tfv_field_num  ON task_field_values (field_id, num_value);
`

// v3（2026-11-26，图片附件）：task_images 元数据表。
//   - 图片文件本体在数据库目录的 images/<task_id>/ 下（ImagesDirFor），库里只存
//     元数据与磁盘文件名（stored_name = 图片 id + 扩展名）；删除任务/图片时应用层
//     在事务外连带删文件（文件系统无事务，先库后文件的顺序见 RemoveImage）。
//   - task_id 无外键：与 v1/v2 同一口径，级联由应用层显式执行。
const schemaV3 = `
CREATE TABLE IF NOT EXISTS task_images (
    id          TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7，同时用作磁盘文件名
    task_id     TEXT    NOT NULL,
    file_name   TEXT    NOT NULL,               -- 原始文件名（展示用）
    stored_name TEXT    NOT NULL,               -- 磁盘文件名 = <id>.<扩展名>
    mime        TEXT    NOT NULL,               -- image/png | image/jpeg | image/gif
    size_bytes  INTEGER NOT NULL,
    position    INTEGER NOT NULL DEFAULT 0,     -- 显示顺序，小在前
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_task_images_task ON task_images (task_id, position);
`

// v4（2026-11-26，文件附件）：task_files 元数据表（与 task_images 同构，两种模式）。
//   - copy：文件拷入数据库目录的 files/<task_id>/ 下（stored_name = <id>.<扩展名>），
//     与源文件解耦，删除附件时连带删文件；
//   - ref：只存源文件绝对路径（src_path），不拷贝文件，kind 仍为 ref。
//   - task_id 无外键：与 v1-v3 同一口径，级联由应用层显式执行。
const schemaV4 = `
CREATE TABLE IF NOT EXISTS task_files (
    id          TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7
    task_id     TEXT    NOT NULL,
    file_name   TEXT    NOT NULL,               -- 原始文件名（展示用）
    kind        TEXT    NOT NULL CHECK (kind IN ('copy', 'ref')),
    stored_name TEXT,                           -- copy 模式 <id>.<扩展名>；ref 模式 NULL
    src_path    TEXT,                           -- ref 模式源文件绝对路径；copy 模式 NULL
    size_bytes  INTEGER NOT NULL,
    position    INTEGER NOT NULL DEFAULT 0,     -- 显示顺序，小在前
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_task_files_task ON task_files (task_id, position);
`

// v5（2026-11-26，视图偏好持久化）：app_prefs 单行表，承载任务清单的
// 状态 tab、筛选条件、排序、分组（ViewPrefs JSON）。单用户桌面应用，
// 主键固定 1；写侧全量覆盖（UPSERT），无历史版本需求。
const schemaV5 = `
CREATE TABLE IF NOT EXISTS app_prefs (
    id    INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    prefs TEXT    NOT NULL
);
`

// v6（2026-11-26，归档与知识文档）：tasks 增加 archived_at 列（见下方
// migrationSteps）。
//   - NULL = 未归档（默认，存量任务自动落此值）；非 NULL = 归档时间（UTC 毫秒）。
//   - 「归档必已完成」不变式由应用层保证（Archive 只接受 status=1；Reopen 顺带
//     清空归档），SQLite 的 ALTER TABLE ADD COLUMN 无法写跨列 CHECK。
//   - 已归档任务从全部常规视图隐去（GUI 状态 tab / MCP list_tasks 默认口径，
//     见 query.go 的 Archived 筛选与 TaskFilter.Archived 默认值）。

// v7（2026-12-04，日历多视图）：tasks 增加 start_at 列（任务开始日期）。
//   - NULL = 未设置；非 NULL = 本地日期零点的 UTC 毫秒。与 due_at 组成
//     [开始, 结束] 闭区间，日历按区间每一天上历（见 calendar_range.go）。

// v8（2026-12-08，任务动态）：task_comments 评论表（AI 协作回路）。
//   - AI 客户端经 MCP add_comment 把进度/结论写成任务动态，GUI 详情抽屉时间线
//     展示；人也可以在抽屉里回评。协调过程进应用，不再散落在外部通道。
//   - task_id 无外键：与 v1-v4 同一口径，级联删除由应用层在 Remove 事务内
//     显式执行（见 task_repo.go Remove 与 comment.go removeTaskComments）。
const schemaV8 = `
CREATE TABLE IF NOT EXISTS task_comments (
    id         TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7，字典序≈创建时间序
    task_id    TEXT    NOT NULL,
    author     TEXT    NOT NULL,               -- 来源角色展示名：GUI 固定「我」；MCP 为 author 参数（缺省 AI）
    source     TEXT    NOT NULL
               CHECK (source IN ('gui', 'mcp')),
    body       TEXT    NOT NULL,               -- 1~2000 字符（应用层校验）
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_task_comments_task ON task_comments (task_id, created_at);
`

// v10（2026-12-10，移动端配对持久化）：mobile_config 单行表，承载局域网
// 移动端服务的访问令牌与端口。重启后 URL 稳定（端口+令牌不变），手机扫码
// 一次长期可用；端口被占回退随机端口时由 GUI 侧回写实际值。
//   - 与 app_prefs 分表：app_prefs 由前端 SavePrefs 全量覆盖（两个写入方共用
//     一行会互相覆盖），mobile_config 只有 GUI 装配层读写，单行 id=1。
//   - token 明文存库：与任务数据同目录同权限，威胁模型一致（能读库即能读数据）。
const schemaV10 = `
CREATE TABLE IF NOT EXISTS mobile_config (
    id    INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    token TEXT    NOT NULL,
    port  INTEGER NOT NULL DEFAULT 0   -- 0 = 未固定（首启或上次端口被占回退）
);
`

// v11（2026-12-10，GUI 内置 AI）：三张表承载本地 AI 能力的配置与对话持久化。
//   - ai_config 单行表：模型接入配置（协议/base_url/api_key/model/人设/参数）。
//     与 app_prefs 分表原因同 mobile_config（app_prefs 由前端 SavePrefs 全量
//     覆盖，两个写入方共用一行会互相覆盖）；写方只有设置页经 TaskService，
//     读方是 GUI 侧 AI 引擎。MCP 模式不读写本表。
//   - ai_sessions / ai_messages：多轮对话会话与消息，重启不丢。role 取
//     user/assistant/tool；assistant 消息的 tool_calls_json 记模型发起的工具
//     调用数组，tool 消息以 tool_call_id 关联其中一次调用、tool_name 记工具名。
//   - api_key 明文存库：同 mobile_config token 口径（同目录同权限，威胁模型一致）。
const schemaV11 = `
CREATE TABLE IF NOT EXISTS ai_config (
    id          INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    protocol    TEXT    NOT NULL DEFAULT '',   -- openai / anthropic / gemini
    base_url    TEXT    NOT NULL DEFAULT '',   -- 空 = 用协议默认端点
    api_key     TEXT    NOT NULL DEFAULT '',
    model       TEXT    NOT NULL DEFAULT '',
    persona     TEXT    NOT NULL DEFAULT '',   -- 个性化 agent 人设（system 前缀）
    params_json TEXT    NOT NULL DEFAULT '{}', -- 预留扩展（temperature 等）
    updated_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS ai_sessions (
    id         TEXT    NOT NULL PRIMARY KEY,
    title      TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL           -- 最后一次追加消息的时间（列表按它倒序）
);
CREATE TABLE IF NOT EXISTS ai_messages (
    id              TEXT    NOT NULL PRIMARY KEY,
    session_id      TEXT    NOT NULL,
    role            TEXT    NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content         TEXT    NOT NULL DEFAULT '',
    tool_calls_json TEXT,                -- assistant：发起的工具调用 JSON 数组
    tool_call_id    TEXT,                -- tool：对应的调用 id
    tool_name       TEXT,                -- tool：被调用的工具名
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ai_messages_session ON ai_messages (session_id, created_at);
`

// v12（2026-12-11，父子任务）：tasks 增加 parent_id 列（单层子任务）。
//   - NULL = 顶层任务；非 NULL = 父任务 id（UUIDv7）。单层口径：父任务不能再有
//     父任务（最深两层）；「目标存在/非自身/目标无父」由应用层校验——ADD COLUMN
//     写不了跨行约束。parent_id 无外键（v1-v8 口径），删除/归档/完成的级联与
//     守卫语义由应用层在 task_repo.go 显式执行。

// v13（2026-12-11，AI 消息耗时）：ai_messages 增加 duration_ms 列。
//   - NULL = 无耗时（user 消息恒无；存量 assistant/tool 消息也为 NULL）；
//     非 NULL = 该消息对应生成的毫秒耗时（AI 引擎回填，2026-12-11-chat-timing）。
//   - 每轮生成耗时记在该轮 assistant 消息上；工具执行耗时记在对应 tool 消息上。
//     用户消息不记耗时（不是生成产出）。存量行为 NULL，前端按「无耗时」隐藏。

// v14/v15（2026-12-12，联网搜索）：ai_config 增加 search_provider /
// search_api_key 两列。
//   - search_provider：联网搜索源（''=不启用；'bing'=抓 Bing 中文结果页，
//     免 key；'tavily'=Tavily 搜索 API，需 key）。GUI 内置 AI 引擎据此决定
//     是否给模型叠加 web_search 工具；MCP 的 30 工具口径不变，不受影响。
//   - search_api_key：搜索源 API key。仅 tavily 使用且必填（store 校验），
//     其余源恒空串。明文存储，与 api_key 同一安全水位（DPAPI 加密同为
//     后续项）。

// v16（2026-12-14，可执行命令）：ai_config 增加 run_command_enabled 列。
//   - 1 = 给 GUI 内置 AI 助手叠加 run_command 工具（执行本机命令，Windows
//     cmd），0 = 不暴露。用户 2026-12-14 拍板不做白名单/确认弹窗（工程底线
//     仍保留：超时杀死、输出截断），开关是整体逃生口。默认 1（用户点名要
//     该能力）。GUI 专属能力，MCP 的 30 工具口径不变。

// v17（2026-12-15，任务定时/重复）：tasks 增加 recurrence 列。
//   - NULL 或空串 = 未定时；非空 = 标准 5 段 cron 表达式（分 时 日 月 周），
//     如 `0 9 * * 1-5`（工作日 9:00）。简易表单只是本字段的图形化生成器，
//     落库仍是同一份 cron 字符串（一种存储、两种编辑器）。
//   - 只做结构校验（recurrence.go 的 ValidateRecurrence），不物化发生行：
//     日历按规则在可见窗口内虚拟展开各次发生日（见 calendar_range.go 与
//     前端 frontend/src/recurrence.ts）。「完成」作用于任务整体，后续发生日
//     仍按规则显示。

// v18（2026-12-15，聊天附件）：ai_messages 增加 attachments_json 列。
//   - NULL / 空串 = 无附件（存量消息）。非空 = 附件元数据 JSON 数组
//     （store.ChatAttachment：id/file_name/mime/size/stored_name/kind/…）。
//   - 文件本体存 <数据目录>/chat/<session_id>/<uuid><ext>（见 ai_attachment.go）；
//     删除会话时连同目录一起清理。图片作为多模态内容发给模型，文本文件内联
//     正文，其余二进制文件给出落盘路径（助手可经 run_command 读取）。
//   - 不存 base64：content 列有 20 万字符上限，图片数据只在请求时从磁盘现读。

// v19（2026-12-17，Markdown 笔记）：note_config 单行表，存笔记存储目录。
// 与 app_prefs 分表原因同 mobile_config（app_prefs 由前端 SavePrefs 全量覆盖）。
// 空串 = 用默认目录 <数据目录>/notes；非空 = 用户指定的绝对路径（真实 .md 文件目录）。
const schemaV19 = `
CREATE TABLE IF NOT EXISTS note_config (
    id        INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    notes_dir TEXT    NOT NULL DEFAULT ''
);
`

// v20（2026-12-17，本地备份）：新增 backup_config 单行表。
//   - 备份产物是数据目录下 todo-YYYYMMDD-HHMMSS.db 一致性快照（VACUUM INTO，
//     见 backup.go），读写与主库同目录同权限，不另设备份目录。
//   - enabled = 每日自动备份巡检开关（启动时检查，≥24h 才补一次；0 = 关，
//     手动备份不受影响）；keep = 滚动保留份数，应用层钳制 1~30。
//   - 与 app_prefs 分表原因同 ai_config：app_prefs 由前端 SavePrefs 全量
//     覆盖，两个写入方共用一行会互相覆盖；本表写方只有设置页经 TaskService。
//     MCP 模式不读写本表（备份是纯 GUI 侧能力）。
//   - 号段说明：备份与笔记两条线并行开发时都占过 v19，合并后笔记留 v19、
//     备份顺延 v20；迁移按 user_version 升序补跑，旧库两张表都不会漏建。
const schemaV20 = `
CREATE TABLE IF NOT EXISTS backup_config (
    id         INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    enabled    INTEGER NOT NULL DEFAULT 1,
    keep       INTEGER NOT NULL DEFAULT 7,
    updated_at INTEGER NOT NULL
);
`

// v23（2026-12-30，AI 工具权限闸门）：tool_permissions 覆盖表 + ai_tool_audit 审计表。
//   - tool_permissions 只存用户对默认策略的覆盖（按工具名一行，设置页写）；
//     无覆盖行的工具用代码内默认策略（guiweb 工具注册表：只读 allow、普通写
//     confirm、删除/批量/run_command deny），表清空 = 全部回默认。GUI 内置
//     AI 引擎在 tool-call 分发处逐一裁决；MCP stdio 模式（P2）后续接入。
//   - ai_tool_audit append-only：每次工具调用一条（含被拒绝/禁止的），只追加
//     不更新。args_hash 是参数 SHA-256 前 16 hex——不存参数原文（可能含任务
//     标题等用户内容），审计口径是「谁在哪个会话对哪个工具做了什么决策」。
//   - 写入方只有 guiweb 引擎；MCP 模式不启动 AI，不碰这两张表。
const schemaV23 = `
CREATE TABLE IF NOT EXISTS tool_permissions (
    tool_name  TEXT    NOT NULL PRIMARY KEY,   -- 工具名（30 个 MCP 工具 + web_search/run_command）
    policy     TEXT    NOT NULL
               CHECK (policy IN ('allow', 'confirm', 'deny')), -- allow=允许 confirm=需确认 deny=禁止
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ai_tool_audit (
    id         TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7
    session_id TEXT    NOT NULL,               -- AI 会话 id（ai_sessions.id）
    tool       TEXT    NOT NULL,               -- 工具名
    source     TEXT    NOT NULL
               CHECK (source IN ('gui', 'mobile')), -- 入口：gui=桌面聊天 mobile=移动端聊天
    policy     TEXT    NOT NULL
               CHECK (policy IN ('allow', 'confirm', 'deny')), -- 调用命中的策略
    decision   TEXT    NOT NULL
               CHECK (decision IN ('allowed', 'approved', 'remember_approved',
                                   'denied', 'auto_denied', 'blocked')), -- 准入决策
    ok         INTEGER,                        -- 执行结果 1成功 0失败；NULL=未执行（拒绝/禁止/取消）
    args_hash  TEXT    NOT NULL DEFAULT '',    -- 参数 SHA-256 前 16 hex（脱敏，不存原文）
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ata_created ON ai_tool_audit (created_at);
`

// 当前最新 schema 版本。
const latestVersion = 23

// migrationStep 一步迁移。schema 建表脚本全部 IF NOT EXISTS，重复执行无害；
// alter 是 ADD COLUMN 步骤，重复执行会报 duplicate column，迁移时先查列，
// 已存在（历史版本非原子迁移可能留下的「列已加、版本没写」状态）则跳过。
type migrationStep struct {
	version int
	schema  string
	alter   *alterStep
	// custom 是需要多语句（含数据搬运/重建表）的复杂迁移钩子；schema/alter 均为空时执行。
	custom func(tx *sql.Tx) error
}

// alterStep 一条 ADD COLUMN（SQLite 无 ADD COLUMN IF NOT EXISTS）。
type alterStep struct {
	table, column, definition string
}

// migrationSteps 按版本升序；新增版本时追加一步并同步 latestVersion。
var migrationSteps = []migrationStep{
	{version: 1, schema: schemaV1},
	{version: 2, schema: schemaV2},
	{version: 3, schema: schemaV3},
	{version: 4, schema: schemaV4},
	{version: 5, schema: schemaV5},
	{version: 6, alter: &alterStep{"tasks", "archived_at", "INTEGER"}},
	{version: 7, alter: &alterStep{"tasks", "start_at", "INTEGER"}},
	{version: 8, schema: schemaV8},
	{version: 9, custom: migrateV9TaskStatusThreeState},
	{version: 10, schema: schemaV10},
	{version: 11, schema: schemaV11},
	{version: 12, alter: &alterStep{"tasks", "parent_id", "TEXT"}},
	{version: 13, alter: &alterStep{"ai_messages", "duration_ms", "INTEGER"}},
	{version: 14, alter: &alterStep{"ai_config", "search_provider", "TEXT NOT NULL DEFAULT ''"}},
	{version: 15, alter: &alterStep{"ai_config", "search_api_key", "TEXT NOT NULL DEFAULT ''"}},
	{version: 16, alter: &alterStep{"ai_config", "run_command_enabled", "INTEGER NOT NULL DEFAULT 1"}},
	{version: 17, alter: &alterStep{"tasks", "recurrence", "TEXT"}},
	{version: 18, alter: &alterStep{"ai_messages", "attachments_json", "TEXT"}},
	{version: 19, schema: schemaV19},
	{version: 20, schema: schemaV20},
	// v21/v22（2026-12-22，单次定时执行）：run_at = 到点调起 AI 助手会话的时刻，
	// run_fired_at = 实际触发时刻（NULL=未触发，防重启/轮询重复执行）。
	{version: 21, alter: &alterStep{"tasks", "run_at", "INTEGER"}},
	{version: 22, alter: &alterStep{"tasks", "run_fired_at", "INTEGER"}},
	{version: 23, schema: schemaV23},
}

// migrate 把数据库升到 latestVersion。每步迁移与 user_version 的写入在同一个
// 事务里提交（2026-12-08）：中途崩溃时两者一起回滚，下次启动从上一步重放——
// 旧实现里 DDL 已执行、版本号最后才写，中途退出会让下次启动重放 ALTER 报
// duplicate column，GUI 与 MCP 都打不开库。版本比程序新时拒绝打开（降级运行
// 会误写旧结构）。
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("读取 user_version 失败: %w", err)
	}
	if version > latestVersion {
		return fmt.Errorf("数据库 schema 版本 v%d 比本程序支持的 v%d 新，请升级程序后再打开", version, latestVersion)
	}
	for _, step := range migrationSteps {
		if version >= step.version {
			continue
		}
		if err := runMigrationStep(db, step); err != nil {
			return err
		}
		version = step.version
	}
	return nil
}

// runMigrationStep 在一个事务里执行一步迁移并写入该步的 user_version。
func runMigrationStep(db *sql.DB, step migrationStep) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开始 v%d 迁移事务失败: %w", step.version, err)
	}
	defer tx.Rollback()
	if step.schema != "" {
		if _, err := tx.Exec(step.schema); err != nil {
			return fmt.Errorf("执行 v%d 迁移失败: %w", step.version, err)
		}
	}
	if step.alter != nil {
		exists, err := columnExists(tx, step.alter.table, step.alter.column)
		if err != nil {
			return fmt.Errorf("检查 v%d 迁移的表结构失败: %w", step.version, err)
		}
		if !exists {
			if _, err := tx.Exec(fmt.Sprintf(
				"ALTER TABLE %s ADD COLUMN %s %s",
				step.alter.table, step.alter.column, step.alter.definition,
			)); err != nil {
				return fmt.Errorf("执行 v%d 迁移失败: %w", step.version, err)
			}
		}
	}
	if step.custom != nil {
		if err := step.custom(tx); err != nil {
			return fmt.Errorf("执行 v%d 自定义迁移失败: %w", step.version, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", step.version)); err != nil {
		return fmt.Errorf("写入 user_version 失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 v%d 迁移失败: %w", step.version, err)
	}
	return nil
}

// columnExists 报告表里是否已有该列（PRAGMA table_info）。
func columnExists(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// migrateV9TaskStatusThreeState 把任务状态从两态（0=进行中 1=已完成）扩到三态
// （0=待开始 1=进行中 2=已完成），并放宽 status 的 CHECK 约束。
//   - SQLite 改列 CHECK 无法 ALTER，须重建 tasks 表：建 new_tasks（新 CHECK
//     status IN (0,1,2) + completed_at 不变式改 status=2）→ 搬数据 → 改名。
//   - 存量映射：旧 0(进行中)→1(进行中)，旧 1(已完成)→2(已完成)；新建默认 0(待开始)。
//     completed_at 不变式同步：旧 status=1 有 completed_at → 新 status=2。
//   - tasks 的 task_id 引用表（comments/values/images/files）均无外键（v1-v8 口径），
//     重建表不影响它们；索引 idx_tasks_due_at/status 随表删除，重建后补建。
func migrateV9TaskStatusThreeState(tx *sql.Tx) error {
	const createNew = `
CREATE TABLE tasks_new (
    id           TEXT    NOT NULL PRIMARY KEY,
    title        TEXT    NOT NULL,
    description  TEXT,
    priority     INTEGER NOT NULL DEFAULT 0
                 CHECK (priority IN (0, 1, 2, 3)),
    due_at       INTEGER,
    start_at     INTEGER,
    archived_at  INTEGER,
    status       INTEGER NOT NULL DEFAULT 0
                 CHECK (status IN (0, 1, 2)),          -- 0=待开始 1=进行中 2=已完成
    completed_at INTEGER
                 CHECK (status = 2 OR completed_at IS NULL), -- 行级不变式
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);`
	const copyData = `
INSERT INTO tasks_new (id, title, description, priority, due_at, start_at, archived_at,
                       status, completed_at, created_at, updated_at)
SELECT id, title, description, priority, due_at, start_at, archived_at,
       CASE status WHEN 1 THEN 2 ELSE 1 END,  -- 旧 1(完成)→2，旧 0(进行中)→1
       completed_at, created_at, updated_at
FROM tasks;`
	var stmts = []string{
		createNew,
		copyData,
		`DROP TABLE tasks;`,
		`ALTER TABLE tasks_new RENAME TO tasks;`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_due_at ON tasks (due_at);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks (status);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_archived_at ON tasks (archived_at);`,
	}
	for _, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			return err
		}
	}
	return nil
}
