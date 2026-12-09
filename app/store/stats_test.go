// 任务概览统计（Stats）的存储层测试：口径与仪表盘一致（未归档为总口径）。
package store

import (
	"testing"
	"time"
)

func TestStats(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)
	due := func(offset time.Duration) *int64 {
		ms := now.Add(offset).UnixMilli()
		return &ms
	}

	// 未归档口径：逾期 1、今天到期 1、未来 1（不计入逾期/今天）、无期限 1
	seed := []struct {
		title    string
		priority int
		at       *int64
		done     bool
		archive  bool
	}{
		{"逾期任务", 3, due(-1 * time.Hour), false, false},
		{"今天到期任务", 2, due(2 * time.Hour), false, false},
		{"未来任务", 1, due(48 * time.Hour), false, false},
		{"无期限任务", 0, nil, false, false},
		{"已完成任务", 2, nil, true, false},
		{"已归档任务", 3, due(-2 * time.Hour), true, true},
	}
	var archivedID string
	for i, item := range seed {
		task, err := repo.Create(TaskInput{Title: item.title, Priority: item.priority, DueAt: item.at})
		if err != nil {
			t.Fatal(err)
		}
		if item.done {
			if _, err = repo.Complete(task.ID); err != nil {
				t.Fatal(err)
			}
		}
		if item.archive {
			archivedID = task.ID
			if i != len(seed)-1 {
				t.Fatal("用例约定：归档项放最后")
			}
		}
	}
	if _, err := repo.Archive(archivedID); err != nil {
		t.Fatal(err)
	}

	stats, err := repo.Stats(now)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 5 {
		t.Fatalf("未归档总数应为 5：%d", stats.Total)
	}
	if stats.Active != 4 || stats.Completed != 1 {
		t.Fatalf("进行中/完成计数错误：%+v", stats)
	}
	if stats.Overdue != 1 {
		t.Fatalf("逾期应只含已完成之外且早于 now 的 1 项：%d", stats.Overdue)
	}
	if stats.DueToday != 1 {
		t.Fatalf("今天到期应为 1 项：%d", stats.DueToday)
	}
	if stats.Archived != 1 {
		t.Fatalf("已归档应为 1 项：%d", stats.Archived)
	}
	if stats.ByPriority != ([4]int{1, 1, 2, 1}) {
		t.Fatalf("优先级分布应为 无1 低1 中2 高1（归档项不计）：%v", stats.ByPriority)
	}
}

func TestStatsEmpty(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	stats, err := repo.Stats(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 0 || stats.Archived != 0 || stats.ByPriority != ([4]int{}) {
		t.Fatalf("空库统计应全零：%+v", stats)
	}
}
