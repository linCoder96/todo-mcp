// 备份 bindings 与启动巡检测试：临时库，不碰真实数据（storage_test.go 同款）。
package guiweb

import (
	"testing"

	"todo-mcp/app/store"
)

// newBackupTestEnv 开临时库 + 服务，返回可直接调用的 service 与 repo。
func newBackupTestEnv(t *testing.T) (*TaskService, *store.TaskRepo) {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("APPDATA", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	if err := store.SetDataLocation(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetDataLocation("") })
	return newTestService(t)
}

// TestBackupBindings 绑定层往返：读默认配置 → 改 keep → 立即备份 → 列表/删除。
func TestBackupBindings(t *testing.T) {
	svc, repo := newBackupTestEnv(t)

	cfg, err := svc.BackupConfig()
	if err != nil {
		t.Fatalf("BackupConfig: %v", err)
	}
	if !cfg.Enabled || cfg.Keep != 7 {
		t.Fatalf("默认配置应为开启/7 份，得到 %+v", cfg)
	}

	cfg.Keep = 3
	if err := svc.SaveBackupConfig(cfg); err != nil {
		t.Fatalf("SaveBackupConfig: %v", err)
	}
	if cfg, _ := svc.BackupConfig(); cfg.Keep != 3 {
		t.Fatalf("保存后应读回 keep=3，得到 %d", cfg.Keep)
	}

	name, err := svc.BackupNow()
	if err != nil {
		t.Fatalf("BackupNow: %v", err)
	}
	list, err := svc.ListBackups()
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(list) != 1 || list[0].Name != name {
		t.Fatalf("列表应只有 %q，得到 %+v", name, list)
	}
	if err := svc.DeleteBackup(name); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
	if list, _ = svc.ListBackups(); len(list) != 0 {
		t.Fatalf("删除后应无备份: %+v", list)
	}
	_ = repo // newTestService 双返回，保持签名一致
}

// TestBackupPatrolSkippedWhenFresh 巡检：24h 内有备份 → 不补。
func TestBackupPatrolSkippedWhenFresh(t *testing.T) {
	_, repo := newBackupTestEnv(t)
	if _, err := repo.BackupNow(); err != nil {
		t.Fatalf("BackupNow: %v", err)
	}
	backupPatrol(repo) // 不应新增备份（panic 也算失败）
	list, _ := repo.ListBackups()
	if len(list) != 1 {
		t.Fatalf("24h 内巡检不应补备份，列表: %+v", list)
	}
}

// TestBackupPatrolRunsWhenDue 巡检：从未备份 → 补一次；enabled=false → 跳过。
func TestBackupPatrolRunsWhenDue(t *testing.T) {
	_, repo := newBackupTestEnv(t)

	backupPatrol(repo) // 从未备份 → 应补
	list, _ := repo.ListBackups()
	if len(list) != 1 {
		t.Fatalf("从未备份时巡检应补一次，列表: %+v", list)
	}

	// 关开关后再清掉备份，巡检也不应再补
	if err := repo.SaveBackupConfig(&store.BackupConfig{Enabled: false, Keep: 7}); err != nil {
		t.Fatalf("SaveBackupConfig: %v", err)
	}
	for _, b := range list {
		if err := repo.DeleteBackup(b.Name); err != nil {
			t.Fatalf("DeleteBackup: %v", err)
		}
	}
	backupPatrol(repo)
	if list, _ = repo.ListBackups(); len(list) != 0 {
		t.Fatalf("enabled=false 巡检不应补备份: %+v", list)
	}
}
