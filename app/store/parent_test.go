package store

// 父子任务语义测试（2026-12-11-task-parent-child）。
// 语义口径（闸门 1 拍板）：单层父子（父不能再有父，最深两层）；
// 完成拒绝式（父存在未完成子时不可完成，见 task 3 用例）；删除/归档级联（task 3）。
// 本文件覆盖挂靠校验、换父补丁、parent 筛选与进度查询。

import (
	"errors"
	"strings"
	"testing"
)

// mustCreate 是测试里的确定性创建：失败直接 Fatal。
func mustCreate(t *testing.T, repo *TaskRepo, in TaskInput) *Task {
	t.Helper()
	task, err := repo.Create(in)
	if err != nil {
		t.Fatalf("创建任务 %q 失败: %v", in.Title, err)
	}
	return task
}

func mustComplete(t *testing.T, repo *TaskRepo, id string) {
	t.Helper()
	if _, err := repo.Complete(id); err != nil {
		t.Fatalf("完成任务 %s 失败: %v", id, err)
	}
}

// TestCreateSubtaskAndProgress：创建子任务、父子关系落库、进度查询随完成更新。
func TestCreateSubtaskAndProgress(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务：上线功能"))
	child := mustCreate(t, repo, TaskInput{Title: "子任务：写测试", ParentID: &parent.ID})

	stored, err := repo.Get(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ParentID == nil || *stored.ParentID != parent.ID {
		t.Fatalf("子任务 parent_id = %v，期望 %s", stored.ParentID, parent.ID)
	}
	root, err := repo.Get(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if root.ParentID != nil {
		t.Fatalf("顶层任务 parent_id 应为 nil，得到 %v", *root.ParentID)
	}

	done, total, err := repo.SubtaskProgress(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done != 0 || total != 1 {
		t.Fatalf("初始进度应 0/1，得到 %d/%d", done, total)
	}
	mustComplete(t, repo, child.ID)
	if done, total, _ = repo.SubtaskProgress(parent.ID); done != 1 || total != 1 {
		t.Fatalf("完成后进度应 1/1，得到 %d/%d", done, total)
	}
}

// TestParentBindingValidation：挂靠目标必须是「存在 + 顶层 + 未完成 + 未归档」。
func TestParentBindingValidation(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	nope := "0not-exist"
	if _, err := repo.Create(TaskInput{Title: "孤儿", ParentID: &nope}); err == nil {
		t.Fatal("挂到不存在的父任务应报错")
	} else if !strings.Contains(err.Error(), "父任务不存在") {
		t.Fatalf("错误应说明父任务不存在: %v", err)
	}

	parent := mustCreate(t, repo, input("父任务"))
	sub := mustCreate(t, repo, TaskInput{Title: "子任务", ParentID: &parent.ID})
	if _, err := repo.Create(TaskInput{Title: "孙任务", ParentID: &sub.ID}); err == nil {
		t.Fatal("挂到子任务（三层）应报错")
	} else if !strings.Contains(err.Error(), "顶层") {
		t.Fatalf("错误应说明只能挂顶层: %v", err)
	}

	// 按拒绝式语义收口：先完成子任务，父任务才能完成（guard 见 task 3 用例）。
	mustComplete(t, repo, sub.ID)
	mustComplete(t, repo, parent.ID)
	if _, err := repo.Create(TaskInput{Title: "迟到的子任务", ParentID: &parent.ID}); err == nil {
		t.Fatal("给已完成的父任务加子任务应报错")
	} else if !strings.Contains(err.Error(), "已完成") {
		t.Fatalf("错误应说明父任务已完成: %v", err)
	}

	if _, err := repo.Archive(parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(TaskInput{Title: "给归档父加子", ParentID: &parent.ID}); err == nil {
		t.Fatal("给已归档的父任务加子任务应报错")
	} else if !strings.Contains(err.Error(), "归档") {
		t.Fatalf("错误应说明父任务已归档: %v", err)
	}
}

// TestUpdateReparent：换父 / 回顶层 / 自挂拒绝 / 带子任务的任务不能变子任务。
func TestUpdateReparent(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parentA := mustCreate(t, repo, input("父A"))
	parentB := mustCreate(t, repo, input("父B"))
	child := mustCreate(t, repo, TaskInput{Title: "子任务", ParentID: &parentA.ID})

	if _, err := repo.Update(child.ID, TaskPatch{ParentID: new(new(parentB.ID))}); err != nil {
		t.Fatalf("换父失败: %v", err)
	}
	if got, _ := repo.Get(child.ID); got.ParentID == nil || *got.ParentID != parentB.ID {
		t.Fatalf("换父后 parent_id 应为 %s，得到 %v", parentB.ID, got.ParentID)
	}

	if _, err := repo.Update(child.ID, TaskPatch{ParentID: new((*string)(nil))}); err != nil {
		t.Fatalf("显式置空回顶层失败: %v", err)
	}
	if got, _ := repo.Get(child.ID); got.ParentID != nil {
		t.Fatalf("置空后 parent_id 应为 nil，得到 %v", got.ParentID)
	}

	if _, err := repo.Update(parentB.ID, TaskPatch{ParentID: new(new(parentB.ID))}); err == nil {
		t.Fatal("挂到自己应报错")
	} else if !strings.Contains(err.Error(), "自己") {
		t.Fatalf("错误应说明不能挂到自己: %v", err)
	}

	// child 挂回 A；再给 B 新配一个子任务，此时把 B 挂到 A 应被拒绝（B 变子后
	// 它的子会变成三层）。
	if _, err := repo.Update(child.ID, TaskPatch{ParentID: new(new(parentA.ID))}); err != nil {
		t.Fatalf("child 挂回 A 失败: %v", err)
	}
	mustCreate(t, repo, TaskInput{Title: "B的子任务", ParentID: &parentB.ID})
	if _, err := repo.Update(parentB.ID, TaskPatch{ParentID: new(new(parentA.ID))}); err == nil {
		t.Fatal("已有子任务的任务再挂父应报错（会变成三层）")
	} else if !strings.Contains(err.Error(), "子任务") {
		t.Fatalf("错误应说明已有子任务: %v", err)
	}

	// 缺席补丁不动 parent_id。
	if _, err := repo.Update(child.ID, TaskPatch{Title: new(new("改名不改父子"))}); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.Get(child.ID); got.ParentID == nil || *got.ParentID != parentA.ID {
		t.Fatalf("缺席补丁不应改 parent_id，得到 %v", got.ParentID)
	}
}

// TestListFilterByParent：parent_id 筛选（子任务 / 仅顶层）互不串扰。
func TestListFilterByParent(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务"))
	child1 := mustCreate(t, repo, TaskInput{Title: "子1", ParentID: &parent.ID})
	child2 := mustCreate(t, repo, TaskInput{Title: "子2", ParentID: &parent.ID})
	other := mustCreate(t, repo, input("无关顶层任务"))

	byParent := parent.ID
	res, err := repo.Query(ListQuery{ParentID: &byParent, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || len(res.Tasks) != 2 {
		t.Fatalf("按父筛选应得 2 条子任务，得到 total=%d len=%d", res.Total, len(res.Tasks))
	}
	seen := map[string]bool{}
	for _, task := range res.Tasks {
		seen[task.ID] = true
	}
	if !seen[child1.ID] || !seen[child2.ID] || seen[other.ID] {
		t.Fatal("按父筛选结果集不含预期的两条子任务（或混入了无关任务）")
	}

	res, err = repo.Query(ListQuery{OnlyTopLevel: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || len(res.Tasks) != 2 {
		t.Fatalf("仅顶层应得 2 条（父+无关），得到 total=%d len=%d", res.Total, len(res.Tasks))
	}
	for _, task := range res.Tasks {
		if task.ID == child1.ID || task.ID == child2.ID {
			t.Fatal("仅顶层结果不应包含子任务")
		}
	}

	// 两者同设时 OnlyTopLevel 优先（互斥语义，映射层保证不同时出现，store 兜底）。
	res, err = repo.Query(ListQuery{ParentID: &byParent, OnlyTopLevel: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 {
		t.Fatalf("OnlyTopLevel 应优先，得到 %d 条", res.Total)
	}
}

// TestCompleteParentGuard：拒绝式完成——父存在未完成子任务时 complete 被拒，
// 错误列出未完成子任务标题；全部子完成后再完成父成功。
func TestCompleteParentGuard(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务"))
	c1 := mustCreate(t, repo, TaskInput{Title: "子一", ParentID: &parent.ID})
	c2 := mustCreate(t, repo, TaskInput{Title: "子二", ParentID: &parent.ID})
	mustComplete(t, repo, c2.ID)

	_, err := repo.Complete(parent.ID)
	if err == nil {
		t.Fatal("存在未完成子任务时完成父任务应被拒绝")
	}
	if !strings.Contains(err.Error(), "未完成的子任务") || !strings.Contains(err.Error(), "子一") {
		t.Fatalf("错误应列出未完成子任务: %v", err)
	}
	got, _ := repo.Get(parent.ID)
	if got.Status != StatusPending {
		t.Fatalf("被拒后父任务状态不应变化，得到 %d", got.Status)
	}

	mustComplete(t, repo, c1.ID)
	if _, err := repo.Complete(parent.ID); err != nil {
		t.Fatalf("子任务全部完成后父任务应可完成: %v", err)
	}
}

// TestRemoveCascade：删除父任务级联物理删除全部子任务及其附属数据；单删子任务不影响父。
func TestRemoveCascade(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务"))
	c1 := mustCreate(t, repo, TaskInput{Title: "子一", ParentID: &parent.ID})
	c2 := mustCreate(t, repo, TaskInput{Title: "子二", ParentID: &parent.ID})
	if _, err := repo.AddComment(c1.ID, "mcp", "AI", "进度备注"); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Remove(parent.ID); err != nil {
		t.Fatalf("删除父任务失败: %v", err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		if _, err := repo.Get(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("子任务 %s 应已级联删除，得到 %v", id, err)
		}
	}
	var comments int
	if err := db.QueryRow(`SELECT COUNT(*) FROM task_comments`).Scan(&comments); err != nil {
		t.Fatal(err)
	}
	if comments != 0 {
		t.Fatalf("子任务动态应级联清空，剩 %d 条", comments)
	}

	// 单删子任务不影响父任务。
	p2 := mustCreate(t, repo, input("父二"))
	s2 := mustCreate(t, repo, TaskInput{Title: "子二一", ParentID: &p2.ID})
	if _, err := repo.Remove(s2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(p2.ID); err != nil {
		t.Fatalf("删除子任务不应影响父任务: %v", err)
	}
}

// TestReopenCascade：重开父任务时子任务级联退出归档（评审修复：与归档级联
// 对称——否则「父活跃而子仍归档」打破子树闭合）。
func TestReopenCascade(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务"))
	c1 := mustCreate(t, repo, TaskInput{Title: "子一", ParentID: &parent.ID})
	c2 := mustCreate(t, repo, TaskInput{Title: "子二", ParentID: &parent.ID})
	for _, id := range []string{c1.ID, c2.ID, parent.ID} {
		mustComplete(t, repo, id)
	}
	if _, err := repo.Archive(parent.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Reopen(parent.ID); err != nil {
		t.Fatalf("重开父任务失败: %v", err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		if got, _ := repo.Get(id); got.ArchivedAt != nil {
			t.Fatalf("子任务 %s 应随父重开级联退出归档", id)
		}
	}
}

// TestArchiveCascade：归档/取消归档父任务时子任务级联联动（拍板语义①）。
func TestArchiveCascade(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)

	parent := mustCreate(t, repo, input("父任务"))
	c1 := mustCreate(t, repo, TaskInput{Title: "子一", ParentID: &parent.ID})
	c2 := mustCreate(t, repo, TaskInput{Title: "子二", ParentID: &parent.ID})
	for _, id := range []string{c1.ID, c2.ID, parent.ID} {
		mustComplete(t, repo, id)
	}

	if _, err := repo.Archive(parent.ID); err != nil {
		t.Fatalf("归档父任务失败: %v", err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		if got, _ := repo.Get(id); got.ArchivedAt == nil {
			t.Fatalf("子任务 %s 应随父级联归档", id)
		}
	}

	if _, err := repo.Unarchive(parent.ID); err != nil {
		t.Fatalf("取消归档父任务失败: %v", err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		if got, _ := repo.Get(id); got.ArchivedAt != nil {
			t.Fatalf("子任务 %s 应随父级联取消归档", id)
		}
	}
}
