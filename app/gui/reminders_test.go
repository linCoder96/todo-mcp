package gui

// 到期提醒（reminders.go）的测试（2026-12-08 补）：此前整个文件没有测试。
// 重点回归「曾经的 store 级 200 钳制让第 201 条起永不提醒」；顺带覆盖
// 提前/逾期窗口边界与同任务同到期时间的去重。

import (
	"testing"
	"time"

	"todo-mcp/app/store"
)

func TestDueRemindersWindowsAndDedup(t *testing.T) {
	m, repo := newTestModel(t)
	now := time.Now()
	dueAt := func(offset time.Duration) *int64 {
		ms := now.Add(offset).UTC().UnixMilli()
		return &ms
	}
	// 205 条 30 分钟内到期（>200：钳制回归闸）+ 1 条逾期 1 小时（窗口内）
	// + 1 条逾期 49 小时（窗口外，不提醒）。
	for range 205 {
		if _, err := repo.Create(store.TaskInput{Title: "到期批量", DueAt: dueAt(30 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.Create(store.TaskInput{Title: "刚逾期", DueAt: dueAt(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(store.TaskInput{Title: "逾期已久", DueAt: dueAt(-49 * time.Hour)}); err != nil {
		t.Fatal(err)
	}

	notified := map[string]int64{}
	reminders := m.dueReminders(now, notified)
	if len(reminders) != 206 {
		t.Fatalf("应提醒 206 条（205 批量 + 1 刚逾期；逾期已久在窗口外），得到 %d——200 截断回归？", len(reminders))
	}
	// 同一轮重扫：水位去重，不重复提醒
	again := m.dueReminders(now, notified)
	if len(again) != 0 {
		t.Fatalf("同一到期时间不应重复提醒：%d", len(again))
	}
}

func TestCountLineFor(t *testing.T) {
	cases := []struct {
		total, loaded int
		want          string
	}{
		{5, 5, "共 5 项"},
		{0, 0, "共 0 项"},
		{305, 200, "共 305 项，已加载前 200 项"},
	}
	for _, c := range cases {
		if got := countLineFor(c.total, c.loaded); got != c.want {
			t.Fatalf("countLineFor(%d, %d) = %q，期望 %q", c.total, c.loaded, got, c.want)
		}
	}
}
