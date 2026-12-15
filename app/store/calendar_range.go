package store

// 日历范围查询（2026-12-04，日历多视图）：按可见日期区间取任务，供月/周/日
// 视图在格内直接画任务块。与 List 的区别：
//   - 口径是「区间交集」而不是分页列表：截止日、开始日、完成日任一落在区间内，
//     或任务区间覆盖整个可见范围，都算命中；
//   - 定时任务（recurrence 非空）额外命中：发生锚点（start_at，缺失取 created_at）
//     早于窗口末尾即返回——前端按规则在可见窗口内展开各次发生日（不物化）；
//   - 不套用 200 条分页上限（按可见日期范围查询天然有界），仅保留守护上限；
//   - 排序按截止/开始时间升序，绘图侧再按日分桶。

// calendarRangeLimit 是范围查询的守护上限：单用户桌面应用，正常单月任务远小于
// 此值；异常数据（例如把几年任务都塞进同一天）时截断而不是把界面拖垮。
const calendarRangeLimit = 5000

// ListCalendarRange 返回与本地日期区间 [from, to) 有交集的未归档任务。
// from/to 是 UTC epoch 毫秒（调用方以本地零点构造）。
func (r *TaskRepo) ListCalendarRange(from, to int64) ([]*Task, error) {
	rows, err := r.db.Query(
		`SELECT `+taskColumns+` FROM tasks
		 WHERE archived_at IS NULL AND (
			(due_at IS NOT NULL AND due_at >= ? AND due_at < ?) OR
			(start_at IS NOT NULL AND start_at >= ? AND start_at < ?) OR
			(start_at IS NOT NULL AND due_at IS NOT NULL AND start_at < ? AND due_at >= ?) OR
			(completed_at IS NOT NULL AND completed_at >= ? AND completed_at < ?) OR
			(recurrence IS NOT NULL AND recurrence <> '' AND COALESCE(start_at, created_at) < ?)
		 )
		 ORDER BY due_at ASC, start_at ASC, id ASC LIMIT ?`,
		from, to, from, to, from, to, from, to, to, calendarRangeLimit,
	)
	if err != nil {
		return nil, err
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.loadDetailsFor(r.db, tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}
