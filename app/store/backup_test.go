package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newBackupTestRepo 开临时目录的测试库（绝不碰真实数据）。
func newBackupTestRepo(t *testing.T) *TaskRepo {
	t.Helper()
	db, err := OpenAt(filepath.Join(t.TempDir(), "todo.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewTaskRepo(db)
}

// TestBackupConfigDefaults 无行时读出默认配置（开启、保留 7 份）。
func TestBackupConfigDefaults(t *testing.T) {
	repo := newBackupTestRepo(t)
	cfg, err := repo.LoadBackupConfig()
	if err != nil {
		t.Fatalf("LoadBackupConfig: %v", err)
	}
	if !cfg.Enabled || cfg.Keep != BackupKeepDefault {
		t.Fatalf("默认配置应为 enabled=true keep=7，得到 %+v", cfg)
	}
}

// TestBackupConfigRoundTrip 保存后原样读回；keep 越界被钳制。
func TestBackupConfigRoundTrip(t *testing.T) {
	repo := newBackupTestRepo(t)

	if err := repo.SaveBackupConfig(&BackupConfig{Enabled: false, Keep: 12}); err != nil {
		t.Fatalf("SaveBackupConfig: %v", err)
	}
	cfg, err := repo.LoadBackupConfig()
	if err != nil {
		t.Fatalf("LoadBackupConfig: %v", err)
	}
	if cfg.Enabled || cfg.Keep != 12 {
		t.Fatalf("读回应为 enabled=false keep=12，得到 %+v", cfg)
	}

	// 越界钳制：0 → 1，99 → 30
	if err := repo.SaveBackupConfig(&BackupConfig{Enabled: true, Keep: 0}); err != nil {
		t.Fatalf("SaveBackupConfig(keep=0): %v", err)
	}
	if cfg, _ := repo.LoadBackupConfig(); cfg.Keep != 1 {
		t.Fatalf("keep=0 应钳到 1，得到 %d", cfg.Keep)
	}
	if err := repo.SaveBackupConfig(&BackupConfig{Enabled: true, Keep: 99}); err != nil {
		t.Fatalf("SaveBackupConfig(keep=99): %v", err)
	}
	if cfg, _ := repo.LoadBackupConfig(); cfg.Keep != 30 {
		t.Fatalf("keep=99 应钳到 30，得到 %d", cfg.Keep)
	}
}

// TestBackupNowListAndWhitelist 备份产物命名正确；列表只含白名单文件；
// 主库本体与 WAL/journal、无关文件不被列入。
func TestBackupNowListAndWhitelist(t *testing.T) {
	repo := newBackupTestRepo(t)

	name, err := repo.BackupNow()
	if err != nil {
		t.Fatalf("BackupNow: %v", err)
	}
	if !backupFileRe.MatchString(name) {
		t.Fatalf("备份名 %q 应匹配 todo-YYYYMMDD-HHMMSS.db", name)
	}

	// 产物应落在数据目录的 backups/ 子目录（不与正本混放）
	root, _ := repo.DataRoot()
	if _, err := os.Stat(filepath.Join(root, "backups", name)); err != nil {
		t.Fatalf("备份应写到 backups/ 子目录: %v", err)
	}

	// WAL/journal 旁路文件在连接打开期间被锁定，无法手工创建；在名字层
	// 断言正则永不匹配它们（白名单不伤主库本体的保障就在这一层）。
	for _, guarded := range []string{"todo.db", "todo.db-wal", "todo.db-shm", "todo.db-journal"} {
		if backupFileRe.MatchString(guarded) {
			t.Fatalf("白名单不应匹配主库/旁路文件名 %q", guarded)
		}
	}

	// 塞入可创建的无关文件，列表不应收录
	junk := []string{"random.txt", "notes.db", "todo-2026.db"}
	for _, j := range junk {
		if err := os.WriteFile(filepath.Join(root, j), []byte("x"), 0o644); err != nil {
			t.Fatalf("写 %s: %v", j, err)
		}
	}
	// backups/ 里塞一个不匹配白名单的文件，也不应被收录
	if err := os.WriteFile(filepath.Join(root, "backups", "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("写备份目录杂项: %v", err)
	}

	list, err := repo.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 1 || list[0].Name != name {
		t.Fatalf("列表应只有 %q，得到 %+v", name, list)
	}
	if list[0].Size <= 0 {
		t.Fatalf("备份应有非零体积: %+v", list[0])
	}

	// 快照内容可打开且带 schema（VACUUM INTO 的产物是真库）
	snap, err := OpenAt(filepath.Join(root, name))
	if err != nil {
		t.Fatalf("打开备份快照失败: %v", err)
	}
	_ = snap.Close()
}

// TestBackupRollingRetention 备份 keep+1 次，应剩 keep 份且删的是最旧的。
func TestBackupRollingRetention(t *testing.T) {
	repo := newBackupTestRepo(t)
	if err := repo.SaveBackupConfig(&BackupConfig{Enabled: true, Keep: 3}); err != nil {
		t.Fatalf("SaveBackupConfig: %v", err)
	}

	const total = 4 // keep+1：触发一次滚动
	var first string
	for i := 0; i < total; i++ {
		name, err := repo.BackupNow()
		if err != nil {
			t.Fatalf("BackupNow #%d: %v", i+1, err)
		}
		if i == 0 {
			first = name
		}
		time.Sleep(1100 * time.Millisecond) // 文件名精确到秒，必须跨秒
	}

	list, err := repo.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("应保留 3 份，得到 %d: %+v", len(list), list)
	}
	for _, b := range list {
		if b.Name == first {
			t.Fatalf("最旧的 %q 应被清理", first)
		}
	}
}

// TestBackupSameSecondSuffix 同秒连做两次备份，第二个文件带 -2 序列。
func TestBackupSameSecondSuffix(t *testing.T) {
	repo := newBackupTestRepo(t)

	n1, err := repo.BackupNow()
	if err != nil {
		t.Fatalf("BackupNow #1: %v", err)
	}
	n2, err := repo.BackupNow()
	if err != nil {
		t.Fatalf("BackupNow #2: %v", err)
	}
	if n1 == n2 {
		t.Fatalf("同秒两次备份名应不同：%s", n1)
	}
	if !strings.Contains(n2, "-2.db") {
		t.Fatalf("第二个备份名 %q 应带 -2 序列", n2)
	}
	list, err := repo.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应有两份备份，得到 %d", len(list))
	}
}

// TestDeleteBackupPathSafety 删除只认白名单名；穿越与本体拒绝；不存在幂等。
func TestDeleteBackupPathSafety(t *testing.T) {
	repo := newBackupTestRepo(t)
	name, err := repo.BackupNow()
	if err != nil {
		t.Fatalf("BackupNow: %v", err)
	}

	// 非法名：路径穿越、目录分隔符、todo.db 本体、空串
	for _, bad := range []string{"", "../todo.db", "todo.db", "todo.db-wal",
		"sub/todo-20260101-000000.db", "..\\todo-20260101-000000.db", "x.db"} {
		if err := repo.DeleteBackup(bad); err == nil {
			t.Fatalf("非法名 %q 应被拒绝", bad)
		}
	}

	// 幂等：先真删一次，再删同一名字不报错
	if err := repo.DeleteBackup(name); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
	if err := repo.DeleteBackup(name); err != nil {
		t.Fatalf("重复删除应幂等: %v", err)
	}
	list, _ := repo.ListBackups()
	if len(list) != 0 {
		t.Fatalf("删除后列表应为空，得到 %+v", list)
	}
}

// TestLatestBackupTime 巡检依据：无备份返回 0，有备份返回最新的。
func TestLatestBackupTime(t *testing.T) {
	repo := newBackupTestRepo(t)
	if got, err := repo.LatestBackupTime(); err != nil || got != 0 {
		t.Fatalf("无备份应返回 0，得到 %d err=%v", got, err)
	}
	if _, err := repo.BackupNow(); err != nil {
		t.Fatalf("BackupNow: %v", err)
	}
	got, err := repo.LatestBackupTime()
	if err != nil {
		t.Fatalf("LatestBackupTime: %v", err)
	}
	if got <= 0 {
		t.Fatalf("备份后应返回正时间戳，得到 %d", got)
	}
}
