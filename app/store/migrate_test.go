package store

// 迁移的可重放性测试（2026-12-08）：此前迁移是「逐步裸执行 DDL、最后才写一次
// user_version」，中途退出会让下次启动重放 ALTER 报 duplicate column，
// GUI 与 MCP 都打不开库——本文件就是那个场景的回归闸。

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// rawOpen 绕过 store.OpenAt（它会跑迁移），直接开一个连接手工搭旧版本库。
func rawOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

// buildDBAt 手工把库搭到指定版本（模拟某个历史版本发布的库）。
func buildDBAt(t *testing.T, path string, version int) {
	t.Helper()
	db := rawOpen(t, path)
	for _, step := range migrationSteps {
		if step.version > version {
			break
		}
		if step.schema != "" {
			if _, err := db.Exec(step.schema); err != nil {
				t.Fatalf("搭 v%d 失败: %v", step.version, err)
			}
		}
		if step.alter != nil {
			if _, err := db.Exec(fmt.Sprintf(
				"ALTER TABLE %s ADD COLUMN %s %s",
				step.alter.table, step.alter.column, step.alter.definition,
			)); err != nil {
				t.Fatalf("搭 v%d 失败: %v", step.version, err)
			}
		}
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		t.Fatal(err)
	}
}

// userVersion 读当前库的 schema 版本。
func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

// TestMigrateFromEachOldVersion：从每个历史版本升级都应到最新，且升级后能
// 正常写入 v7 的 start_at（列真的存在，不是只写了版本号）。
func TestMigrateFromEachOldVersion(t *testing.T) {
	for version := 1; version < latestVersion; version++ {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "todo.db")
			buildDBAt(t, path, version)

			db, err := OpenAt(path)
			if err != nil {
				t.Fatalf("从 v%d 打开失败: %v", version, err)
			}
			defer db.Close()
			if got := userVersion(t, db); got != latestVersion {
				t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
			}
			repo := NewTaskRepo(db)
			start := int64(1765000000000)
			task, err := repo.Create(TaskInput{Title: "升级后写入", StartAt: &start})
			if err != nil {
				t.Fatalf("升级后写入失败: %v", err)
			}
			if task.StartAt == nil || *task.StartAt != start {
				t.Fatal("升级后 start_at 列不可用")
			}
		})
	}
}

// TestMigrateRecoversAppliedAlterWithoutVersionBump：旧迁移实现的致命状态——
// v6/v7 的 ALTER 已执行、user_version 还停在 5（中途退出）——旧代码下次启动重放
// ALTER 报 duplicate column，库永久打不开；新实现查列跳过、补版本号，自愈。
func TestMigrateRecoversAppliedAlterWithoutVersionBump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	db := rawOpen(t, path)
	for _, step := range migrationSteps {
		if step.version > 5 {
			break
		}
		if _, err := db.Exec(step.schema); err != nil {
			t.Fatalf("搭 v%d 失败: %v", step.version, err)
		}
	}
	// 模拟旧实现：v6/v7 的 ALTER 裸执行成功、版本号没写就退出
	for _, ddl := range []string{
		"ALTER TABLE tasks ADD COLUMN archived_at INTEGER",
		"ALTER TABLE tasks ADD COLUMN start_at INTEGER",
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 5"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	reopened, err := OpenAt(path)
	if err != nil {
		t.Fatalf("「列已加、版本没写」的库应能自愈打开，实际失败: %v", err)
	}
	defer reopened.Close()
	if got := userVersion(t, reopened); got != latestVersion {
		t.Fatalf("自愈后应为 v%d，得到 v%d", latestVersion, got)
	}
	repo := NewTaskRepo(reopened)
	if _, err := repo.Create(TaskInput{Title: "自愈后写入"}); err != nil {
		t.Fatalf("自愈后写入失败: %v", err)
	}
}

// TestOpenRejectsNewerSchemaVersion：版本比程序新的库拒绝打开（旧实现会静默
// 继续运行，误把新库当旧结构读写）。
func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	db := rawOpen(t, path)
	if _, err := db.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", latestVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	_, err := OpenAt(path)
	if err == nil {
		t.Fatal("版本比程序新的库应拒绝打开")
	}
	if !strings.Contains(err.Error(), "比本程序支持") {
		t.Fatalf("错误应说明版本过新: %v", err)
	}
}

// TestMigrateV12ParentColumn：v12 给 tasks 加 parent_id（父子任务，2026-12-11）。
// 升级后存量行 parent_id 必须全 NULL（旧行为零变化），且列真实可用——COUNT(parent_id)
// 在列不存在时直接报 SQL 错，顺带当列存在性断言用。
func TestMigrateV12ParentColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 11) // 搭一个 v11 库并写入存量任务
	old := rawOpen(t, path)
	if _, err := old.Exec(`INSERT INTO tasks (id, title, priority, status, created_at, updated_at)
		VALUES ('0old-task', '存量任务', 0, 0, 1765000000000, 1765000000000)`); err != nil {
		t.Fatalf("搭存量任务失败: %v", err)
	}
	_ = old.Close()

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("打开应完成迁移: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	var total, withParent int
	if err := db.QueryRow(`SELECT COUNT(*), COUNT(parent_id) FROM tasks`).Scan(&total, &withParent); err != nil {
		t.Fatalf("读 parent_id 失败（列缺失?）: %v", err)
	}
	if total != 1 || withParent != 0 {
		t.Fatalf("存量任务应 1 行且 parent_id 全 NULL，得到 total=%d withParent=%d", total, withParent)
	}
	if _, err := db.Exec(`UPDATE tasks SET parent_id = '0root' WHERE id = '0old-task'`); err != nil {
		t.Fatalf("parent_id 列应可写: %v", err)
	}
}

// TestMigrateV13DurationColumn：v13 给 ai_messages 加 duration_ms（AI 消息耗时，
// 2026-12-11-chat-timing）。升级后存量消息 duration_ms 全 NULL（旧行为零变化），
// 列真实可写。COUNT(duration_ms) 在列缺失时直接报 SQL 错，兼作列存在性断言。
func TestMigrateV13DurationColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 12) // 搭一个 v12 库并写入存量会话与消息
	old := rawOpen(t, path)
	if _, err := old.Exec(`INSERT INTO ai_sessions (id, title, created_at, updated_at)
		VALUES ('s-old', '存量会话', 1765000000000, 1765000000000)`); err != nil {
		t.Fatalf("搭存量会话失败: %v", err)
	}
	if _, err := old.Exec(`INSERT INTO ai_messages (id, session_id, role, content, created_at)
		VALUES ('m-old', 's-old', 'assistant', '存量回复', 1765000000000)`); err != nil {
		t.Fatalf("搭存量消息失败: %v", err)
	}
	_ = old.Close()

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("打开应完成迁移: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	var total, withDuration int
	if err := db.QueryRow(`SELECT COUNT(*), COUNT(duration_ms) FROM ai_messages`).Scan(&total, &withDuration); err != nil {
		t.Fatalf("读 duration_ms 失败（列缺失?）: %v", err)
	}
	if total != 1 || withDuration != 0 {
		t.Fatalf("存量消息应 1 行且 duration_ms 全 NULL，得到 total=%d withDuration=%d", total, withDuration)
	}
	if _, err := db.Exec(`UPDATE ai_messages SET duration_ms = 42 WHERE id = 'm-old'`); err != nil {
		t.Fatalf("duration_ms 列应可写: %v", err)
	}
}

// TestMigrateV14V15SearchColumns：v14/v15 给 ai_config 加 search_provider /
// search_api_key（联网搜索，2026-12-12）。升级后存量配置两列均为空串默认值
// （旧行为零变化），列真实可写。
func TestMigrateV14V15SearchColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 13) // 搭一个 v13 库并写入存量配置行
	old := rawOpen(t, path)
	if _, err := old.Exec(`INSERT INTO ai_config (id, protocol, model, updated_at)
		VALUES (1, 'openai', 'deepseek-chat', 1765000000000)`); err != nil {
		t.Fatalf("搭存量配置失败: %v", err)
	}
	_ = old.Close()

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("打开应完成迁移: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	var provider, key string
	if err := db.QueryRow(`SELECT search_provider, search_api_key FROM ai_config WHERE id = 1`).Scan(&provider, &key); err != nil {
		t.Fatalf("读搜索列失败（列缺失?）: %v", err)
	}
	if provider != "" || key != "" {
		t.Fatalf("存量配置搜索列应为空串默认值: %q %q", provider, key)
	}
	if _, err := db.Exec(`UPDATE ai_config SET search_provider = 'bing' WHERE id = 1`); err != nil {
		t.Fatalf("search_provider 列应可写: %v", err)
	}
}

// TestMigrateV16RunCommandColumn：v16 给 ai_config 加 run_command_enabled
// （可执行命令，2026-12-14）。默认值 1=开——存量配置直接获得该能力（用户
// 点名要），开关关闭是主动选择而非静默缺失。
func TestMigrateV16RunCommandColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 15) // 搭一个 v15 库并写入存量配置行
	old := rawOpen(t, path)
	if _, err := old.Exec(`INSERT INTO ai_config (id, protocol, model, updated_at)
		VALUES (1, 'openai', 'deepseek-chat', 1765000000000)`); err != nil {
		t.Fatalf("搭存量配置失败: %v", err)
	}
	_ = old.Close()

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("打开应完成迁移: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	var runCmd int
	if err := db.QueryRow(`SELECT run_command_enabled FROM ai_config WHERE id = 1`).Scan(&runCmd); err != nil {
		t.Fatalf("读 run_command_enabled 失败（列缺失?）: %v", err)
	}
	if runCmd != 1 {
		t.Fatalf("存量配置应默认开启（1）: %d", runCmd)
	}
	if _, err := db.Exec(`UPDATE ai_config SET run_command_enabled = 0 WHERE id = 1`); err != nil {
		t.Fatalf("列应可写: %v", err)
	}
}

// TestMigrateV17RecurrenceColumn：v17 给 tasks 加 recurrence（任务定时，2026-12-15）。
// 升级后存量任务 recurrence 必须全 NULL（旧行为零变化），且列真实可写。COUNT(recurrence)
// 在列缺失时直接报 SQL 错，顺带当列存在性断言用。
func TestMigrateV17RecurrenceColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 16) // 搭一个 v16 库并写入存量任务
	old := rawOpen(t, path)
	if _, err := old.Exec(`INSERT INTO tasks (id, title, priority, status, created_at, updated_at)
		VALUES ('0old-task', '存量任务', 0, 0, 1765000000000, 1765000000000)`); err != nil {
		t.Fatalf("搭存量任务失败: %v", err)
	}
	_ = old.Close()

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("打开应完成迁移: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	var total, withRecurrence int
	if err := db.QueryRow(`SELECT COUNT(*), COUNT(recurrence) FROM tasks`).Scan(&total, &withRecurrence); err != nil {
		t.Fatalf("读 recurrence 失败（列缺失?）: %v", err)
	}
	if total != 1 || withRecurrence != 0 {
		t.Fatalf("存量任务应 1 行且 recurrence 全 NULL，得到 total=%d withRecurrence=%d", total, withRecurrence)
	}
	if _, err := db.Exec(`UPDATE tasks SET recurrence = '0 9 * * 1-5' WHERE id = '0old-task'`); err != nil {
		t.Fatalf("recurrence 列应可写: %v", err)
	}
}
