package store

import (
	"fmt"
	"time"
)

// 单次定时执行（2026-12-22）：run_at 到点后由 GUI 调度器调起 AI 助手会话执行任务，
// run_fired_at 记录实际触发时刻，防止重启/轮询重复触发。
const dueOnceLimit = 20

// DueOnceTasks 取所有已到期、未触发、未归档的单次定时任务（按 run_at 升序）。
// 只查询，不修改；触发由调度器逐条 MarkRunFired 抢占。
func (r *TaskRepo) DueOnceTasks(now int64) ([]*Task, error) {
	rows, err := r.db.Query(
		`SELECT `+taskColumns+` FROM tasks
		 WHERE run_at IS NOT NULL AND run_fired_at IS NULL AND archived_at IS NULL AND status <> 2 AND run_at <= ?
		 ORDER BY run_at ASC, id ASC LIMIT ?`,
		now, dueOnceLimit,
	)
	if err != nil {
		return nil, fmt.Errorf("查询单次定时任务失败: %w", err)
	}
	defer rows.Close()
	tasks := make([]*Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// MarkRunFired 原子抢占触发权：只有 run_fired_at 仍为 NULL 时写入 now，
// 返回 true 表示本次调用赢得执行权（并发/重启下不会重复触发）；false 表示已被抢占。
func (r *TaskRepo) MarkRunFired(id string, now int64) (bool, error) {
	if now == 0 {
		now = time.Now().UnixMilli()
	}
	res, err := r.db.Exec(
		`UPDATE tasks SET run_fired_at = ?, updated_at = ? WHERE id = ? AND run_fired_at IS NULL AND run_at IS NOT NULL`,
		now, now, id,
	)
	if err != nil {
		return false, fmt.Errorf("标记单次定时已触发失败: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	// n == 0：已被抢占、任务不存在或未设置 run_at；均视为本次不触发。
	return n == 1, nil
}
