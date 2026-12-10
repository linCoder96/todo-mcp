package store

// 日历范围查询与开始日期字段测试（2026-12-04，日历多视图）：
//   - start_at 的创建/读取/清空三态与内置筛选；
//   - ListCalendarRange 的区间交集口径（截止/开始/完成/跨越整个范围）；
//   - 范围查询不套用 List 的 200 条分页上限；
//   - ViewPrefs.CalendarView 持久化。

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// calMs 返回本地某日某时的 epoch 毫秒。
func calMs(t *testing.T, year int, month time.Month, day, hour int) int64 {
	t.Helper()
	return time.Date(year, month, day, hour, 0, 0, 0, time.Local).UnixMilli()
}

func TestStartAtCreateUpdateAndFilter(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	start := calMs(t, 2026, 12, 18, 0)
	due := calMs(t, 2026, 12, 20, 9)
	task, err := repo.Create(TaskInput{Title: "区间任务", StartAt: &start, DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(task.ID)
	if err != nil || got.StartAt == nil || *got.StartAt != start {
		t.Fatalf("开始日期应原样读回：%+v err=%v", got.StartAt, err)
	}

	// 内置筛选：start_at after 12-17。
	value, _ := json.Marshal("2026-12-17T00:00:00+08:00")
	result, err := repo.Query(ListQuery{Filters: []FilterCond{
		{Field: "start_at", Op: OpAfter, Value: value},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 {
		t.Fatalf("start_at after 筛选应命中 1 条：%d", result.Total)
	}

	// 显式 null 清空开始日期。
	cleared, err := repo.Update(task.ID, TaskPatch{StartAt: new((*string)(nil))})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.StartAt != nil {
		t.Fatalf("开始日期应被清空：%+v", cleared.StartAt)
	}
}

func TestListCalendarRange(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	from := calMs(t, 2026, 12, 18, 0)
	to := calMs(t, 2026, 12, 21, 0)

	dueIn := calMs(t, 2026, 12, 19, 9)
	startIn := calMs(t, 2026, 12, 18, 0)
	dueLater := calMs(t, 2026, 12, 20, 18)
	spanFrom := calMs(t, 2026, 12, 10, 0)
	spanTo := calMs(t, 2026, 12, 30, 0)
	doneAt := calMs(t, 2026, 12, 18, 15)
	outsideDue := calMs(t, 2026, 12, 25, 9)

	cases := []struct {
		name      string
		in        TaskInput
		completed *int64
		want      bool
	}{
		{"截止落在区间", TaskInput{Title: "截止在区间", DueAt: &dueIn}, nil, true},
		{"开始落在区间", TaskInput{Title: "开始在区间", StartAt: &startIn, DueAt: &dueLater}, nil, true},
		{"区间跨越整个可见范围", TaskInput{Title: "长区间", StartAt: &spanFrom, DueAt: &spanTo}, nil, true},
		{"只完成日落在区间", TaskInput{Title: "完成日命中", DueAt: &outsideDue}, &doneAt, true},
		{"区间在范围之前", TaskInput{Title: "范围之前", StartAt: &spanFrom, DueAt: new(calMs(t, 2026, 12, 17, 0))}, nil, false},
		{"只有完成日在范围外", TaskInput{Title: "范围之后", DueAt: &outsideDue}, nil, false},
		{"无日期", TaskInput{Title: "无日期"}, nil, false},
	}
	ids := make(map[string]bool, len(cases))
	for _, tc := range cases {
		// CompletedAt 由 Complete 写入；这里需要「完成在区间内但截止在区间外」的
		// 构造，Create 不支持 completed_at，故先建后直接 SQL 回填（测试夹具）。
		task, err := repo.Create(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if tc.completed != nil {
			if _, err := db.Exec(`UPDATE tasks SET status = 2, completed_at = ? WHERE id = ?`,
				*tc.completed, task.ID); err != nil {
				t.Fatal(err)
			}
		}
		ids[task.ID] = tc.want
	}

	// 归档任务即使命中也应排除。
	archDue := calMs(t, 2026, 12, 19, 9)
	archived, err := repo.Create(TaskInput{Title: "归档任务", DueAt: &archDue})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(archived.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Archive(archived.ID); err != nil {
		t.Fatal(err)
	}

	tasks, err := repo.ListCalendarRange(from, to)
	if err != nil {
		t.Fatal(err)
	}
	found := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		found[task.ID] = true
	}
	for id, want := range ids {
		if found[id] != want {
			t.Fatalf("任务 %s 命中=%v，期望 %v", id, found[id], want)
		}
	}
	if found[archived.ID] {
		t.Fatal("归档任务不应出现在日历范围查询里")
	}
}

// TestListCalendarRangeBeyondListLimit：范围查询与 List 都不再有 200 条钳制
// （store 上限自 2026-12-08 起是 RowCeiling，协议 200 在 MCP 侧）。
func TestListCalendarRangeBeyondListLimit(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	const total = 210
	from := calMs(t, 2026, 12, 18, 0)
	to := calMs(t, 2026, 12, 19, 0)
	due := calMs(t, 2026, 12, 18, 9)
	for i := range total {
		if _, err := repo.Create(TaskInput{Title: "批量" + strconv.Itoa(i), DueAt: &due}); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := repo.List(TaskFilter{}, 1000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != total {
		t.Fatalf("List 应返回全部 %d 条（曾经的 200 钳制已移除）：%d", total, len(listed))
	}
	tasks, err := repo.ListCalendarRange(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != total {
		t.Fatalf("范围查询应返回全部 %d 条，得到 %d", total, len(tasks))
	}
}

func TestViewPrefsCalendarView(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	if err := repo.SaveViewPrefs(&ViewPrefs{CalendarView: "week"}); err != nil {
		t.Fatal(err)
	}
	prefs, err := repo.LoadViewPrefs()
	if err != nil || prefs == nil || prefs.CalendarView != "week" {
		t.Fatalf("日历视图偏好应往返一致：%+v err=%v", prefs, err)
	}
}
