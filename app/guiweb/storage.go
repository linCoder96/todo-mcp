// 数据存放位置绑定（2026-12-14）：设置页读取当前路径、探测候选目录、
// 搬迁数据并切换指针；切换后由前端调用 RestartApp 重启（新连接才能生效）。
// 复制/快照/指针语义全部在 app/store/storage.go，本文件只做协议面薄封装。
package guiweb

import (
	"os/exec"

	"todo-mcp/app/store"
)

// StorageInfo 当前数据存放概况（路径、是否自定义、数据库大小）。
func (s *TaskService) StorageInfo() (*store.StorageInfo, error) {
	return s.repo.StorageInfo()
}

// InspectStorageDir 探测候选目录：是否已有 todo.db / 侧路数据、是否为空。
func (s *TaskService) InspectStorageDir(dir string) (*store.StorageDirState, error) {
	return store.InspectStorageDir(dir)
}

// ChangeStorage 切换数据存放位置。useExisting=false 时复制当前数据到空目录；
// true 时直接采用目标目录已有的 todo.db。调用成功后必须重启应用。
func (s *TaskService) ChangeStorage(dir string, useExisting bool) (*store.StorageInfo, error) {
	return s.repo.SwitchStorage(dir, useExisting)
}

// OpenStorageDir 用资源管理器打开当前数据目录，返回目录路径。
func (s *TaskService) OpenStorageDir() (string, error) {
	root, err := s.repo.DataRoot()
	if err != nil {
		return "", err
	}
	if err := exec.Command("explorer", root).Start(); err != nil {
		return root, err
	}
	return root, nil
}

// RestartApp 拉起新进程并退出当前进程（切换存储位置后生效）。
// 单实例锁要求旧进程先退出，重启实现有约 2 秒延迟（见 restart_windows.go）。
func (s *TaskService) RestartApp() error {
	return restartProcess(s.quit)
}
