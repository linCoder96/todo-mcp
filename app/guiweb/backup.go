// 备份绑定（2026-12-17）：设置页备份区的协议面薄封装——配置读写、立即备份、
// 列表/删除/打开目录。快照、白名单清理、钳制等语义全在 app/store/backup.go。
// 启动巡检在 gui.go（本文件只做协议面）。
package guiweb

import (
	"os"
	"os/exec"
	"path/filepath"

	"todo-mcp/app/store"
)

// BackupConfig 读取备份设置（无配置返回默认：开启、保留 7 份）。
func (s *TaskService) BackupConfig() (*store.BackupConfig, error) {
	return s.repo.LoadBackupConfig()
}

// SaveBackupConfig 保存备份设置（keep 越界由 store 钳制）。
func (s *TaskService) SaveBackupConfig(cfg *store.BackupConfig) error {
	return s.repo.SaveBackupConfig(cfg)
}

// BackupNow 立即做一次备份，返回备份文件名。
func (s *TaskService) BackupNow() (string, error) {
	return s.repo.BackupNow()
}

// ListBackups 列出备份（按时间倒序）。
func (s *TaskService) ListBackups() ([]store.BackupInfo, error) {
	return s.repo.ListBackups()
}

// DeleteBackup 删除指定备份（只认白名单名，穿越拒绝）。
func (s *TaskService) DeleteBackup(name string) error {
	return s.repo.DeleteBackup(name)
}

// OpenBackupsDir 用资源管理器打开备份目录（数据目录下 backups/），返回路径。
// 恢复指引在设置页 UI 文案里（requirements.md Q4 口径：不做热恢复）。
func (s *TaskService) OpenBackupsDir() (string, error) {
	root, err := s.repo.DataRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "backups")
	// 目录可能尚不存在（从未备份过）：创建后打开，资源管理器不至于报错。
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := exec.Command("explorer", dir).Start(); err != nil {
		return dir, err
	}
	return dir, nil
}
