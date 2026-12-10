// 任务统计（2026-12-08 v0.3.0「AI 协作回路」）：get_stats 工具的数据层。
// 口径与 GUI 仪表盘一致（未归档为总口径；逾期/今天到期按本地时区当天），
// MCP 层把它映射为协议出参，GUI 侧暂沿用 dashboard.go 的柱状分桶。
package store

import (
	"time"
)

// TaskStats 是任务概览统计；全部计数基于当前数据的一次 List + 一次 Count。
type TaskStats struct {
	Total      int    // 未归档任务数
	Active     int    // 未完成
	Completed  int    // 已完成（含已归档外的全部完成项）
	Overdue    int    // 未完成且到期早于 now
	DueToday   int    // 未完成且到期在 now 当天（本地时区）
	Archived   int    // 已归档任务数
	ByPriority [4]int // 优先级 0~3 的未归档任务数
}

// Stats 汇总任务概览。数据量以 RowCeiling 为上限（与主列表/仪表盘同一安全阀）。
func (r *TaskRepo) Stats(now time.Time) (*TaskStats, error) {
	tasks, err := r.List(TaskFilter{}, RowCeiling, 0)
	if err != nil {
		return nil, err
	}
	archivedCount, err := r.Count(TaskFilter{Archived: new(true)})
	if err != nil {
		return nil, err
	}

	todayEnd := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).UnixMilli()
	ms := now.UnixMilli()
	stats := &TaskStats{Archived: archivedCount, Total: len(tasks)}
	for _, task := range tasks {
		stats.ByPriority[clampPriority(task.Priority)]++
		if task.Status == StatusDone {
			stats.Completed++
			continue
		}
		// Active 口径：未完成（待开始 + 进行中），与 dto.go「Active=未完成」注释一致；
		// 三态下待开始与进行中都算「未完成」，逾期/今天到期的逾期判定也基于它们。
		stats.Active++
		switch {
		case task.DueAt == nil:
		case *task.DueAt < ms:
			stats.Overdue++
		case *task.DueAt < todayEnd:
			stats.DueToday++
		}
	}
	return stats, nil
}

// clampPriority 把越界优先级归到 0（防御脏数据，不让下标 panic）。
func clampPriority(priority int) int {
	if priority < 0 || priority >= 4 {
		return 0
	}
	return priority
}
