// 到期提醒纯逻辑测试（2026-12-09 方向C1，移植 app/gui/reminders_test.go 口径）。
// 走临时库（store.OpenAt），验证即将到期/新逾期窗口与去重水位。
package guiweb

import (
	"testing"
	"time"

	"todo-mcp/app/store"
)

func TestDueRemindersWindowsAndDedup(t *testing.T) {
	_, repo := newTestService(t)
	now := time.Now()
	dueAt := func(offset time.Duration) *int64 {
		ms := now.Add(offset).UTC().UnixMilli()
		return &ms
	}
	// 即将到期（30 分钟内，应在 60 分钟窗口内）、刚逾期（1 小时，24 小时窗口内）、
	// 逾期已久（49 小时，超出 24 小时窗口不提醒）。
	if _, err := repo.Create(store.TaskInput{Title: "即将到期", DueAt: dueAt(30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "刚逾期", DueAt: dueAt(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "逾期已久", DueAt: dueAt(-49 * time.Hour)}); err != nil {
		t.Fatal(err)
	}

	notified := map[string]int64{}
	reminders, err := dueReminders(repo, now, notified)
	if err != nil {
		t.Fatal(err)
	}
	if len(reminders) != 2 {
		t.Fatalf("应提醒 2 条（即将到期 + 刚逾期），实际 %d：%+v", len(reminders), reminders)
	}

	// 同一轮再查：去重水位已记录，应不再产出（同一任务同一到期时间只提醒一次）。
	again, err := dueReminders(repo, now, notified)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("去重后应无新提醒，实际 %d：%+v", len(again), again)
	}
}

func TestDueRemindersIgnoresNoDueAndDone(t *testing.T) {
	_, repo := newTestService(t)
	now := time.Now()
	soon := now.Add(10 * time.Minute).UTC().UnixMilli()
	// 无到期时间 → 不提醒
	if _, err := repo.Create(store.TaskInput{Title: "无期限"}); err != nil {
		t.Fatal(err)
	}
	// 已完成（status=1）即使快到期也不提醒（dueReminders 只扫进行中）
	if _, err := repo.Create(store.TaskInput{Title: "已完成", DueAt: &soon}); err != nil {
		t.Fatal(err)
	}
	// 把它标完成
	tasks, err := repo.List(store.TaskFilter{}, store.RowCeiling, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range tasks {
		if tk.Title == "已完成" {
			if _, err := repo.Complete(tk.ID); err != nil {
				t.Fatal(err)
			}
		}
	}

	notified := map[string]int64{}
	reminders, err := dueReminders(repo, now, notified)
	if err != nil {
		t.Fatal(err)
	}
	if len(reminders) != 0 {
		t.Fatalf("无期限 + 已完成任务都不应提醒，实际 %d：%+v", len(reminders), reminders)
	}
}
