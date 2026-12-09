// 外部写入同步：从 app/gui/sync.go 平移的同一套机制（2026-11-25 引入）。
// MCP 进程往共享 SQLite 写入后，GUI 进程靠 PRAGMA data_version 变化自重查，
// 窗口不必先获得焦点。goroutine 内只读 repo（database/sql 并发安全）。
package guiweb

import (
	"time"

	"todo-mcp/app/store"
)

// syncInterval 探测外部写入的间隔（与旧 GUI 一致：2 秒）。
const syncInterval = 2 * time.Second

// watchExternalWrites 每 every 读一次数据版本；与上次不同（即其它进程提交过）
// 时调用 changed。首次读取失败时下一轮重试；stop 关闭后返回。
func watchExternalWrites(repo *store.TaskRepo, every time.Duration, stop <-chan struct{}, changed func()) {
	last, err := repo.DataVersion()
	have := err == nil
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		version, err := repo.DataVersion()
		if err != nil {
			continue // 下一轮重试
		}
		if have && version != last {
			changed()
		}
		last, have = version, true
	}
}
