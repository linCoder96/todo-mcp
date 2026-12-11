package store

// 父子任务语义（2026-12-11-task-parent-child）。
//
// 语义口径（闸门 1 拍板）：单层父子——父任务必须是「顶层 + 未完成 + 未归档」，
// 子任务不能再挂子任务（最深两层）；完成拒绝式（父存在未完成子时不可完成）；
// 删除与归档级联。守卫与级联的查询都收口在本文件，GUI/MCP/mobile/AI 四端经
// store 共享同一份语义，禁止任何一端重实现。

import (
	"errors"
	"fmt"
)

// checkParentUsable 校验 parentID 可否作为父任务：存在（中文 ErrNotFound 报错）、
// 顶层（子不能再挂子）、未完成（拒绝式完成的前提——父完成后不再长出新子）、
// 未归档（归档父的子树应保持闭合）。selfID 非空时额外禁止挂到自己。
// 只能在事务外调用（内部查 r.db，单连接下事务内会死锁）。
func (r *TaskRepo) checkParentUsable(parentID, selfID string) error {
	if selfID != "" && parentID == selfID {
		return fmt.Errorf("任务不能挂到自己")
	}
	parent, err := scanTask(r.db.QueryRow(`SELECT `+taskColumns+` FROM tasks WHERE id = ?`, parentID))
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("父任务不存在: %s", parentID)
	}
	if err != nil {
		return err
	}
	if parent.ParentID != nil {
		return fmt.Errorf("只能挂到顶层任务（子任务不能再挂子任务，仅支持两层）: %s", parentID)
	}
	if parent.ArchivedAt != nil {
		return fmt.Errorf("父任务已归档，不能再添加子任务: %s", parentID)
	}
	if parent.Status == StatusDone {
		return fmt.Errorf("父任务已完成，不能再添加子任务；如需继续拆解请先重开: %s", parentID)
	}
	return nil
}

// HasChildren 报告任务是否有直接子任务。
func (r *TaskRepo) HasChildren(id string) (bool, error) {
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE parent_id = ?`, id).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// SubtaskProgress 返回父任务的子任务进度（done, total）。子任务含已归档
// （归档必已完成，计为已完成）；无子任务返回 (0, 0, nil)。
func (r *TaskRepo) SubtaskProgress(parentID string) (done, total int, err error) {
	err = r.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(status = ?), 0) FROM tasks WHERE parent_id = ?`,
		StatusDone, parentID,
	).Scan(&total, &done)
	if err != nil {
		return 0, 0, err
	}
	return done, total, nil
}

// unfinishedSubtaskTitles 返回未完成子任务的标题（完成守卫的错误信息用，按
// id 序稳定列出）。事务内传 tx，事务外传 r.db。
func unfinishedSubtaskTitles(q queryer, parentID string) ([]string, error) {
	rows, err := q.Query(
		`SELECT title FROM tasks WHERE parent_id = ? AND status != ? ORDER BY id`,
		parentID, StatusDone,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	titles := make([]string, 0)
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return nil, err
		}
		titles = append(titles, title)
	}
	return titles, rows.Err()
}

// Subtasks 返回父任务的直接子任务（默认排序，含详情）；无子任务返回空切片。
// Limit 给 RowCeiling：Query 不带 Limit 会被钳到 1（防病态数据的默认钳制），
// 这里要的是全部子任务。
func (r *TaskRepo) Subtasks(parentID string) ([]*Task, error) {
	res, err := r.Query(ListQuery{ParentID: &parentID, Limit: RowCeiling})
	if err != nil {
		return nil, err
	}
	return res.Tasks, nil
}

// subtaskIDs 返回父任务的直接子任务 id 列表（task 3 级联删除/归档在事务内
// 使用；事务内传入 tx，事务外传 r.db）。
func subtaskIDs(q queryer, parentID string) ([]string, error) {
	rows, err := q.Query(`SELECT id FROM tasks WHERE parent_id = ? ORDER BY id`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
