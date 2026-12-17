// 每日备份巡检（2026-12-17）：GUI 启动时异步检查「距上次备份 ≥24h」，到期
// 就补一次备份并滚动清理。失败只记 stderr，不弹窗不打断启动。
//
// 口径（requirements.md Q2）：只在启动时检查一次，不常驻定时器——应用不长期
// 挂机，「每日」的实际语义是「每个使用日的首次启动」。若用户改配置前已有
// 备份落在 24h 内，改配置不触发补备份（下一次到期启动才补）。
package guiweb

import (
	"log"
	"time"

	"todo-mcp/app/store"
)

// backupInterval 是巡检的节流阈值。
const backupInterval = 24 * time.Hour

// backupPatrol 备份巡检主体。任何错误只上 stderr。
func backupPatrol(repo *store.TaskRepo) {
	cfg, err := repo.LoadBackupConfig()
	if err != nil {
		log.Printf("备份巡检读取配置失败: %v", err)
		return
	}
	if !cfg.Enabled {
		return
	}
	last, err := repo.LatestBackupTime()
	if err != nil {
		log.Printf("备份巡检查询最近备份失败: %v", err)
		return
	}
	if last > 0 && time.Since(time.UnixMilli(last)) < backupInterval {
		return
	}
	name, err := repo.BackupNow()
	if err != nil {
		log.Printf("自动备份失败: %v", err)
		return
	}
	log.Printf("自动备份完成: %s", name)
}
