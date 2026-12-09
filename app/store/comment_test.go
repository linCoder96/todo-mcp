// 任务动态（task_comments）的存储层测试：写入/升序/校验/级联删除。
package store

import (
	"errors"
	"strings"
	"testing"
)

func TestAddAndListComments(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	task, err := repo.Create(input("有动态的任务"))
	if err != nil {
		t.Fatal(err)
	}

	first, err := repo.AddComment(task.ID, CommentSourceMCP, "AI", "开始处理")
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.AddComment(task.ID, CommentSourceGUI, "我", "  收到，继续  ")
	if err != nil {
		t.Fatal(err)
	}
	if second.Body != "收到，继续" {
		t.Fatalf("内容应去首尾空白：%q", second.Body)
	}

	comments, err := repo.Comments(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("应有 2 条动态，得到 %d", len(comments))
	}
	if comments[0].ID != first.ID || comments[1].ID != second.ID {
		t.Fatalf("动态应按创建先后升序：%v", comments)
	}
	if comments[0].Source != CommentSourceMCP || comments[0].Author != "AI" {
		t.Fatalf("来源与作者应原样保存：%+v", comments[0])
	}
	// 无动态的任务返回空切片
	empty, err := repo.Create(input("安静的任务"))
	if err != nil {
		t.Fatal(err)
	}
	if comments, err = repo.Comments(empty.ID); err != nil || len(comments) != 0 {
		t.Fatalf("无动态应返回空切片：%d err=%v", len(comments), err)
	}
}

func TestAddCommentValidation(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	task, err := repo.Create(input("校验动态的任务"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err = repo.AddComment(task.ID, CommentSourceMCP, "AI", "   "); err == nil || !strings.Contains(err.Error(), "空白") {
		t.Fatalf("空白内容应报错：%v", err)
	}
	if _, err = repo.AddComment(task.ID, "web", "AI", "x"); err == nil || !strings.Contains(err.Error(), "来源") {
		t.Fatalf("非法来源应报错：%v", err)
	}
	if _, err = repo.AddComment(task.ID, CommentSourceMCP, "  ", "x"); err == nil || !strings.Contains(err.Error(), "角色") {
		t.Fatalf("空白作者应报错：%v", err)
	}
	if _, err = repo.AddComment(task.ID, CommentSourceMCP, "AI", strings.Repeat("字", MaxCommentBodyRunes+1)); err == nil {
		t.Fatal("超长内容应报错")
	}
	if _, err = repo.AddComment("no-such-id", CommentSourceMCP, "AI", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("任务不存在应报 ErrNotFound：%v", err)
	}
	// 校验失败的写入不留行
	comments, err := repo.Comments(task.ID)
	if err != nil || len(comments) != 0 {
		t.Fatalf("校验失败不应留行：%d err=%v", len(comments), err)
	}
}

func TestCommentCountLoadedWithTask(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	withTwo, err := repo.Create(input("两条动态"))
	if err != nil {
		t.Fatal(err)
	}
	withOne, err := repo.Create(input("一条动态"))
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := repo.Create(input("没有动态"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.AddComment(withTwo.ID, CommentSourceMCP, "AI", "一"); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.AddComment(withTwo.ID, CommentSourceGUI, "我", "二"); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.AddComment(withOne.ID, CommentSourceMCP, "AI", "一"); err != nil {
		t.Fatal(err)
	}

	got, err := repo.Get(withTwo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CommentCount != 2 {
		t.Fatalf("Get 应带动态条数 2：%d", got.CommentCount)
	}
	tasks, err := repo.List(TaskFilter{}, RowCeiling, 0)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, task := range tasks {
		counts[task.ID] = task.CommentCount
	}
	if counts[withOne.ID] != 1 || counts[quiet.ID] != 0 {
		t.Fatalf("List 的动态条数错误：%v", counts)
	}
}

func TestRemoveTaskCascadesComments(t *testing.T) {
	db, _ := newTestDB(t)
	repo := NewTaskRepo(db)
	task, err := repo.Create(input("要删除的任务"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.AddComment(task.ID, CommentSourceMCP, "AI", "中间状态"); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Remove(task.ID); err != nil {
		t.Fatal(err)
	}
	comments, err := repo.Comments(task.ID)
	if err != nil || len(comments) != 0 {
		t.Fatalf("删除任务应级联删掉动态：%d err=%v", len(comments), err)
	}
}
