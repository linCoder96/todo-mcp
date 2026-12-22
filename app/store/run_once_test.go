package store

import (
	"path/filepath"
	"testing"
	"time"
)

func newRunOnceRepo(t *testing.T) *TaskRepo {
	t.Helper()
	db, err := OpenAt(filepath.Join(t.TempDir(), "todo.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewTaskRepo(db)
}

// AC1：run_at 到期且未触发、未归档的任务进入待触发集；抢占后不再重复触发。
func TestDueOnceTasksAndMarkFired(t *testing.T) {
	repo := newRunOnceRepo(t)
	now := time.Now().UnixMilli()
	due, err := repo.Create(TaskInput{Title: "到点执行", RunAt: new(now - 1000)})
	if err != nil {
		t.Fatal(err)
	}
	later, err := repo.Create(TaskInput{Title: "尚未到期", RunAt: new(now + 60_000)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(TaskInput{Title: "非单次", Recurrence: new("0 9 * * *")}); err != nil {
		t.Fatal(err)
	}
	completed, err := repo.Create(TaskInput{Title: "已完成不算", RunAt: new(now - 1000)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Complete(completed.ID); err != nil {
		t.Fatal(err)
	}
	tasks, err := repo.DueOnceTasks(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].ID != due.ID {
		t.Fatalf("待触发集 = %+v, want only %s", tasks, due.ID)
	}
	ok, err := repo.MarkRunFired(due.ID, now)
	if err != nil || !ok {
		t.Fatalf("首次抢占 = %v,%v", ok, err)
	}
	ok, err = repo.MarkRunFired(due.ID, now)
	if err != nil || ok {
		t.Fatalf("二次抢占应失败: %v,%v", ok, err)
	}
	tasks, err = repo.DueOnceTasks(now)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("触发后不应再待触发: %+v,%v", tasks, err)
	}
	if got := mustGet(t, repo, due.ID).RunFiredAt; got == nil || *got != now {
		t.Fatalf("RunFiredAt = %v, want %d", got, now)
	}
	if got := mustGet(t, repo, later.ID).RunFiredAt; got != nil {
		t.Fatalf("未到期任务不应被标记: %v", got)
	}
}

// AC2：改动 run_at 重置触发水位，清除 run_at 同时清空水位。
func TestUpdateRunAtResetsFired(t *testing.T) {
	repo := newRunOnceRepo(t)
	now := time.Now().UnixMilli()
	task, err := repo.Create(TaskInput{Title: "单次任务", RunAt: &now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.MarkRunFired(task.ID, now); err != nil {
		t.Fatal(err)
	}
	next := time.UnixMilli(now + 60_000).UTC().Format(time.RFC3339)
	updated, err := repo.Update(task.ID, TaskPatch{RunAt: new(&next)})
	if err != nil {
		t.Fatal(err)
	}
	if updated.RunFiredAt != nil {
		t.Fatalf("改时刻后触发水位应重置: %v", updated.RunFiredAt)
	}
	if _, err := repo.MarkRunFired(task.ID, now); err != nil {
		t.Fatal(err)
	}
	cleared, err := repo.Update(task.ID, TaskPatch{RunAt: new(*string)})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.RunAt != nil || cleared.RunFiredAt != nil {
		t.Fatalf("清除单次定时后两列都应为空: %+v", cleared)
	}
}

func mustGet(t *testing.T, repo *TaskRepo, id string) *Task {
	t.Helper()
	task, err := repo.Get(id)
	if err != nil {
		t.Fatalf("Get(%s) 失败: %v", id, err)
	}
	return task
}
