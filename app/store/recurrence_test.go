package store

// 任务定时（recurrence）测试（2026-12-15）：5 段 cron 校验器 + 创建/读取/清空
// 三态往返 + 日历范围查询对定时任务的命中口径。

import (
	"strings"
	"testing"
)

func TestValidateRecurrence(t *testing.T) {
	valid := []string{
		"* * * * *",
		"0 9 * * 1-5",
		"*/15 * * * *",
		"0 0 1 * *",
		"30 8,12,18 * * *",
		"0 9 * * 0",
		"0 9 * * 7",     // 7 = 周日，合法
		"0 23 28-31 * *", // 日字段范围
		"5 4 1,15 * 3",   // 日与周同时指定（标准 cron OR 语义由前端展开处理）
		"0 0 */2 * *",    // 步长在日字段
		"0 6-18/2 * * *", // 范围+步长
		"10/5 * * * *",   // 起点+步长
		" 0 9 * * 1 ",    // 前后空白容忍
	}
	for _, expr := range valid {
		e := expr
		if err := ValidateRecurrence(&e); err != nil {
			t.Errorf("应合法 %q，却报错: %v", expr, err)
		}
	}

	invalid := []struct {
		expr string
		want string // 报错须包含的关键词（中文文案）
	}{
		{"", ""}, // 空串合法（未定时），单独不校验
		{"0 9 * *", "5 段"},
		{"0 9 * * 1-5 extra", "5 段"},
		{"60 9 * * *", "超出范围"},
		{"0 24 * * *", "超出范围"},
		{"0 9 0 * *", "超出范围"},   // 日最小 1
		{"0 9 32 * *", "超出范围"},
		{"0 9 * 0 *", "超出范围"},   // 月最小 1
		{"0 9 * 13 *", "超出范围"},
		{"0 9 * * 8", "超出范围"},   // 周最大 7
		{"0 9 * * -1", "非法数字"},
		{"a 9 * * *", "非法数字"},
		{"5-1 9 * * *", "颠倒"},
		{"0 9 * * */0", "正整数"},
		{"0 9 * * */x", "正整数"},
		{"0 9 * * 1//2", "步长格式"},
		{"0 9 * * 1,", "空项"},
	}
	for _, tc := range invalid {
		if tc.want == "" {
			continue
		}
		e := tc.expr
		err := ValidateRecurrence(&e)
		if err == nil {
			t.Errorf("%q 应非法，却通过了", tc.expr)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q 报错 %q 未含 %q", tc.expr, err.Error(), tc.want)
		}
	}

	// nil 与空串都表示「未定时」，合法。
	if err := ValidateRecurrence(nil); err != nil {
		t.Errorf("nil 应合法（未定时）: %v", err)
	}
	empty := ""
	if err := ValidateRecurrence(&empty); err != nil {
		t.Errorf("空串应合法（未定时）: %v", err)
	}
}

func TestRecurrenceCreateUpdateClear(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	expr := "0 9 * * 1-5"
	task, err := repo.Create(TaskInput{Title: "工作日站会", Recurrence: &expr})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(task.ID)
	if err != nil || got.Recurrence == nil || *got.Recurrence != expr {
		t.Fatalf("定时规则应原样读回：%+v err=%v", got.Recurrence, err)
	}

	// 非法写入被拒（Create）。
	bad := "60 9 * * *"
	if _, err := repo.Create(TaskInput{Title: "坏规则", Recurrence: &bad}); err == nil {
		t.Fatal("非法 cron 应被 Create 拒绝")
	}

	// Update 三态：有值 → 覆盖；显式 null → 清空。
	next := "0 18 * * *"
	updated, err := repo.Update(task.ID, TaskPatch{Recurrence: new(&next)})
	if err != nil || updated.Recurrence == nil || *updated.Recurrence != next {
		t.Fatalf("应覆盖为 %q：%+v err=%v", next, updated.Recurrence, err)
	}
	if _, err := repo.Update(task.ID, TaskPatch{Recurrence: new(&bad)}); err == nil {
		t.Fatal("非法 cron 应被 Update 拒绝")
	}
	cleared, err := repo.Update(task.ID, TaskPatch{Recurrence: new((*string)(nil))})
	if err != nil || cleared.Recurrence != nil {
		t.Fatalf("显式 null 应清空定时：%+v err=%v", cleared.Recurrence, err)
	}

	// 空串清空（前端清除按钮的另一种表达）。
	again := "0 7 * * *"
	if _, err := repo.Update(task.ID, TaskPatch{Recurrence: new(&again)}); err != nil {
		t.Fatal(err)
	}
	empty := ""
	cleared2, err := repo.Update(task.ID, TaskPatch{Recurrence: new(&empty)})
	if err != nil || cleared2.Recurrence != nil {
		t.Fatalf("空串应清空定时：%+v err=%v", cleared2.Recurrence, err)
	}
}

// TestListCalendarRangeRecurrence：定时任务对任意可见窗口命中（锚点早于窗口末尾），
// 锚点晚于窗口末尾的定时任务不命中。
func TestListCalendarRangeRecurrence(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	// 锚点 2026-12-01（无开始日期则退化到 created_at，这里显式给 start_at）。
	anchor := calMs(t, 2026, 12, 1, 0)
	expr := "0 9 * * *"
	recurring, err := repo.Create(TaskInput{Title: "每日提醒", StartAt: &anchor, Recurrence: &expr})
	if err != nil {
		t.Fatal(err)
	}
	// 无定时、无到期也无开始 → 不应命中。
	if _, err := repo.Create(TaskInput{Title: "裸任务"}); err != nil {
		t.Fatal(err)
	}

	from := calMs(t, 2026, 12, 10, 0)
	to := calMs(t, 2026, 12, 17, 0)
	got, err := repo.ListCalendarRange(from, to)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, task := range got {
		if task.ID == recurring.ID {
			found = true
		}
		if task.ID != recurring.ID {
			t.Fatalf("无到期/开始/定时的任务不应命中，见 %q", task.Title)
		}
	}
	if !found {
		t.Fatal("定时任务应对 12-10~12-17 窗口命中")
	}

	// 锚点晚于窗口末尾 → 不命中（避免未来才开始的定时任务污染历史视图）。
	future := calMs(t, 2027, 1, 1, 0)
	futureExpr := "0 9 * * *"
	if _, err := repo.Create(TaskInput{Title: "未来定时", StartAt: &future, Recurrence: &futureExpr}); err != nil {
		t.Fatal(err)
	}
	got2, err := repo.ListCalendarRange(from, to)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range got2 {
		if task.Title == "未来定时" {
			t.Fatal("锚点晚于窗口末尾的定时任务不应命中")
		}
	}
}
