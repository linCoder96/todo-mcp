// 到期提醒：从 app/gui/reminders.go（2026-11-25 ⑤）移植到 web 版，口径保持一致。
// 后台 ticker 定期扫进行中任务的到期时间，即将到期（60 分钟内）/ 新近逾期（24 小时
// 内）产出提醒，经 app.Event.Emit 推给前端用现有 toast 展示——不引入平台相关
// 系统通知 API（web 版无 app.SendNotification 对应物）。同一任务的同一到期时间只
// 提醒一次；进程重启后重新计时。goroutine 内只读 repo（database/sql 并发安全）。
package guiweb

import (
	"fmt"
	"time"

	"todo-mcp/app/store"
)

const (
	remindInterval = 30 * time.Second
	remindAhead    = 60 * time.Minute
	remindOverdue  = 24 * time.Hour
)

// reminder 是一条提醒：title 概述（即将到期/已逾期），body 含任务标题与时间。
type reminder struct{ Title, Body string }

// remindLoop 长活 watcher：每 remindInterval 自查 repo 一次，把本轮应提醒的条目
// 经 emit 送出（emit 回调在事件循环线程执行，Emit 线程安全）。stop 关闭后返回。
// 仅托盘常驻模式启动（关窗即隐藏时进程仍活，提醒照常）；无头核对/测试不启动。
func remindLoop(repo *store.TaskRepo, every time.Duration, stop <-chan struct{}, emit func(reminder)) {
	notified := map[string]int64{} // 仅本 goroutine 读写，无需加锁
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		reminders, err := dueReminders(repo, time.Now(), notified)
		if err != nil {
			continue // 下一轮重试；不打断 ticker
		}
		for _, r := range reminders {
			emit(r)
		}
	}
}

// dueReminders 扫进行中任务，产出本轮应提醒的条目并记录去重水位（同一任务的同一
// 到期时间只提醒一次）。用 store.RowCeiling 取全部进行中任务——曾经的 200 钳制让
// 第 201 条起的到期任务永远不被提醒（旧 GUI 2026-12-08 修复同款）。
func dueReminders(repo *store.TaskRepo, now time.Time, notified map[string]int64) ([]reminder, error) {
	status := 0
	tasks, err := repo.List(store.TaskFilter{Status: &status}, store.RowCeiling, 0)
	if err != nil {
		return nil, err
	}
	reminders := make([]reminder, 0, 2)
	for _, task := range tasks {
		if task.DueAt == nil {
			continue
		}
		due := time.UnixMilli(*task.DueAt)
		until := due.Sub(now)
		var found reminder
		switch {
		case until > 0 && until <= remindAhead:
			found = reminder{"待办即将到期", fmt.Sprintf("《%s》%s 到期", task.Title, due.In(time.Local).Format("01-02 15:04"))}
		case until <= 0 && until > -remindOverdue:
			found = reminder{"待办已逾期", fmt.Sprintf("《%s》原定 %s", task.Title, due.In(time.Local).Format("01-02 15:04"))}
		}
		if found.Title == "" || notified[task.ID] == *task.DueAt {
			continue
		}
		notified[task.ID] = *task.DueAt
		reminders = append(reminders, found)
	}
	return reminders, nil
}
