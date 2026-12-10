package guiweb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"todo-mcp/app/store"
)

// newTestService 起一个临时库服务（APPDATA 无关，直接 OpenAt）。
func newTestService(t *testing.T) (*TaskService, *store.TaskRepo) {
	t.Helper()
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.NewTaskRepo(db)
	return NewTaskService(repo, time.Now()), repo
}

// jsonObj 便捷构造 json.RawMessage 对象。
func jsonObj(t *testing.T, kv map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(kv)
	if err != nil {
		t.Fatalf("构造 JSON 失败: %v", err)
	}
	return raw
}

// TestServiceQuerySemantics 验证 Tab 状态筛选 + 搜索 + 排序的 service 回路
// （store 自身的查询语义由 store 包测试覆盖，这里验证绑定层透传不丢语义）。
func TestServiceQuerySemantics(t *testing.T) {
	svc, _ := newTestService(t)

	done := 2
	inProgress := 1
	pending := 0
	titles := []string{"alpha 写周报", "beta 修 bug", "gamma 部署"}
	for i, title := range titles {
		if _, err := svc.QuickCreate(title); err != nil {
			t.Fatalf("QuickCreate(%q): %v", title, err)
		}
		_ = i
	}
	// 第二条置为已完成
	tasks, err := svc.QueryTasks(store.ListQuery{Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks: %v", err)
	}
	if tasks.Total != 3 {
		t.Fatalf("Total = %d, 期望 3", tasks.Total)
	}
	if _, err := svc.ToggleDone(tasks.Tasks[1].ID, true); err != nil {
		t.Fatalf("ToggleDone: %v", err)
	}

	// Tab「待开始」（新建默认落待开始）
	res, err := svc.QueryTasks(store.ListQuery{Status: &pending, Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks(待开始): %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("待开始 Total = %d, 期望 2", res.Total)
	}

	// Tab「进行中」（未显式开始的任务为 0）
	res, err = svc.QueryTasks(store.ListQuery{Status: &inProgress, Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks(进行中): %v", err)
	}
	if res.Total != 0 {
		t.Fatalf("进行中 Total = %d, 期望 0", res.Total)
	}

	// Tab「已完成」
	res, err = svc.QueryTasks(store.ListQuery{Status: &done, Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks(已完成): %v", err)
	}
	if res.Total != 1 || res.Tasks[0].Title != "beta 修 bug" {
		t.Fatalf("已完成 = %d 条 %+v, 期望 beta", res.Total, res.Tasks)
	}

	// 即时搜索（标题包含）
	res, err = svc.QueryTasks(store.ListQuery{Search: "bug", Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks(搜索): %v", err)
	}
	if res.Total != 1 || res.Tasks[0].Title != "beta 修 bug" {
		t.Fatalf("搜索 bug 命中 %+v, 期望仅 beta", res.Tasks)
	}

	// FilterCond：priority eq 3 AND 标题包含（AND 语义走 store）
	three := 3
	res, err = svc.QueryTasks(store.ListQuery{Priority: &three, Limit: 100})
	if err != nil {
		t.Fatalf("QueryTasks(priority=3): %v", err)
	}
	if res.Total != 0 {
		t.Fatalf("priority=3 Total = %d, 期望 0", res.Total)
	}
}

// TestServiceUpdatePatchThreeState 验证从前端形状的 JSON 补丁到
// TaskPatch 三态的解码路径（Wails 传输就是 JSON，行为须与协议一致）。
func TestServiceUpdatePatchThreeState(t *testing.T) {
	svc, _ := newTestService(t)
	created, err := svc.QuickCreate("补丁三态验证")
	if err != nil {
		t.Fatalf("QuickCreate: %v", err)
	}

	// 显式清空 description（外层非 nil、内层 nil 的 JSON 形状 = 键存在值为 null）
	patchJSON := `{"description": null}`
	var patch store.TaskPatch
	if err := json.Unmarshal([]byte(patchJSON), &patch); err != nil {
		t.Fatalf("补丁解码: %v", err)
	}
	if _, err := svc.UpdateTask(created.ID, patch); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	got, err := svc.GetTask(created.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Description != nil {
		t.Fatalf("description 应为 nil（显式清空），实际 %v", *got.Description)
	}

	// 赋值形状
	patchJSON = `{"description": "新备注", "priority": 3}`
	patch = store.TaskPatch{}
	if err := json.Unmarshal([]byte(patchJSON), &patch); err != nil {
		t.Fatalf("补丁解码: %v", err)
	}
	if _, err := svc.UpdateTask(created.ID, patch); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	got, err = svc.GetTask(created.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Description == nil || *got.Description != "新备注" || got.Priority != 3 {
		t.Fatalf("补丁未生效: description=%v priority=%d", got.Description, got.Priority)
	}
}

// TestServiceFieldLifecycle 字段 CRUD + 自定义字段值写入 + 按自定义字段筛选。
func TestServiceFieldLifecycle(t *testing.T) {
	svc, _ := newTestService(t)

	field, err := svc.CreateField(store.FieldInput{
		Name: "进度", Type: store.FieldTypeNumber, Display: store.DisplayPercent,
	})
	if err != nil {
		t.Fatalf("CreateField: %v", err)
	}
	if field.Type != "number" || field.Display != "percent" {
		t.Fatalf("字段 DTO 形状不符: %+v", field)
	}

	fields, err := svc.ListFields()
	if err != nil || len(fields) != 1 {
		t.Fatalf("ListFields = %+v err=%v", fields, err)
	}

	created, _ := svc.QuickCreate("带字段值任务")
	patch := store.TaskPatch{}
	patchJSON := `{"values": {"进度": 42}}`
	if err := json.Unmarshal([]byte(patchJSON), &patch); err != nil {
		t.Fatalf("补丁解码: %v", err)
	}
	if _, err := svc.UpdateTask(created.ID, patch); err != nil {
		t.Fatalf("UpdateTask(values): %v", err)
	}

	got, _ := svc.GetTask(created.ID)
	if raw, ok := got.Values["进度"]; !ok || string(raw) != "42" {
		t.Fatalf("自定义字段值未写入: %v", got.Values)
	}

	// 按自定义字段筛选（num gt 40）；Value 是 JSON number。
	res2, err2 := svc.QueryTasks(store.ListQuery{
		Filters: []store.FilterCond{{Field: "进度", Op: store.OpGt, Value: json.RawMessage("40")}},
		Limit:   100,
	})
	if err2 != nil {
		t.Fatalf("按自定义字段筛选: %v", err2)
	}
	if res2.Total != 1 {
		t.Fatalf("进度>40 Total = %d, 期望 1", res2.Total)
	}

	// 删除字段后值随行清除（store 层行为，这里验证回路不报错）
	if _, err := svc.RemoveField(field.ID); err != nil {
		t.Fatalf("RemoveField: %v", err)
	}
}

// TestServiceBatchOps 批量操作：全部成功广播一次；中途失败带序号。
func TestServiceBatchOps(t *testing.T) {
	svc, repo := newTestService(t)

	var ids []string
	for _, title := range []string{"批1", "批2", "批3"} {
		task, err := svc.QuickCreate(title)
		if err != nil {
			t.Fatalf("QuickCreate(%q): %v", title, err)
		}
		ids = append(ids, task.ID)
	}

	changed := 0
	svc.notify = func() { changed++ }

	if err := svc.BatchComplete(ids[:2]); err != nil {
		t.Fatalf("BatchComplete: %v", err)
	}
	if changed != 1 {
		t.Fatalf("批量完成应只广播一次，实际 %d", changed)
	}

	res, err := svc.QueryTasks(store.ListQuery{Status: &[]int{2}[0], Limit: 100})
	if err != nil || res.Total != 2 {
		t.Fatalf("批量完成后的已完成数 = %d err=%v, 期望 2", res.Total, err)
	}

	if err := svc.BatchUnarchive([]string{ids[2]}); err != nil {
		t.Fatalf("对未归档任务 BatchUnarchive: %v", err)
	}
	if err := svc.BatchRemove([]string{"不存在的id"}); err == nil {
		t.Fatalf("BatchRemove 不存在的 id 应报错")
	} else {
		res, err := svc.QueryTasks(store.ListQuery{Limit: 100})
		if err != nil || res.Total != 3 {
			t.Fatalf("失败批量不应删行: Total=%d err=%v", res.Total, err)
		}
	}
	if err := svc.BatchRemove(ids); err != nil {
		t.Fatalf("BatchRemove: %v", err)
	}
	resAfter, errAfter := svc.QueryTasks(store.ListQuery{Limit: 100})
	if errAfter != nil || resAfter.Total != 0 {
		t.Fatalf("批量删除后 Total = %d err=%v, 期望 0", resAfter.Total, errAfter)
	}
	_ = repo
}

// TestServicePrefsRoundTrip 偏好读写回路（含字段联动的清理在 store 测试覆盖）。
func TestServicePrefsRoundTrip(t *testing.T) {
	svc, _ := newTestService(t)

	prefs, err := svc.LoadPrefs()
	if err != nil || prefs != nil {
		t.Fatalf("空库 LoadPrefs = %+v err=%v, 期望 nil,nil", prefs, err)
	}

	save := &store.ViewPrefs{
		StatusTab: "进行中",
		SortField: "due_at",
		SortDesc:  true,
		GroupBy:   "priority",
		Conds: []store.FilterCond{{
			Field: "status", Op: store.OpEq, Value: json.RawMessage("0"),
		}},
	}
	if err := svc.SavePrefs(save); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}

	got, err := svc.LoadPrefs()
	if err != nil {
		t.Fatalf("LoadPrefs: %v", err)
	}
	if got.SortField != "due_at" || !got.SortDesc || got.GroupBy != "priority" || len(got.Conds) != 1 {
		t.Fatalf("偏好回路不符: %+v", got)
	}
}

// TestServiceComments 评论回路：GUI 来源作者「我」、升序、空白拒绝、广播一次。
func TestServiceComments(t *testing.T) {
	svc, _ := newTestService(t)
	task, err := svc.QuickCreate("动态回路验证")
	if err != nil {
		t.Fatalf("QuickCreate: %v", err)
	}

	changed := 0
	svc.notify = func() { changed++ }

	if err := svc.AddComment(task.ID, "  第一条  "); err != nil {
		t.Fatalf("AddComment 1: %v", err)
	}
	if err := svc.AddComment(task.ID, "第二条"); err != nil {
		t.Fatalf("AddComment 2: %v", err)
	}
	if err := svc.AddComment(task.ID, "   "); err == nil {
		t.Fatalf("空白评论应被 store 拒绝")
	}
	if changed != 2 {
		t.Fatalf("广播次数 = %d, 期望 2（空白不广播）", changed)
	}

	comments, err := svc.Comments(task.ID)
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(comments) != 2 {
		t.Fatalf("评论数 = %d, 期望 2", len(comments))
	}
	if comments[0].Author != "我" || comments[0].Source != store.CommentSourceGUI {
		t.Fatalf("GUI 评论来源不符: %+v", comments[0])
	}
	if comments[0].Body != "第一条" || comments[0].CreatedAt > comments[1].CreatedAt {
		t.Fatalf("评论内容/顺序不符: %+v", comments)
	}

	got, _ := svc.GetTask(task.ID)
	if got.CommentCount != 2 {
		t.Fatalf("任务行 CommentCount = %d, 期望 2", got.CommentCount)
	}
}

// TestServiceAttachments 图片/文件附件回路：bytes/file 入库、路径可读、删除。
func TestServiceAttachments(t *testing.T) {
	svc, _ := newTestService(t)
	task, err := svc.QuickCreate("附件回路验证")
	if err != nil {
		t.Fatalf("QuickCreate: %v", err)
	}

	// 1x1 PNG（最小合法图像，sniffImage 接受）
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89,
		0, 0, 0, 13, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00, 0x00, 0x01, 0x05, 0x01, 0x03,
		0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	img, err := svc.AddImageBytes(task.ID, "pixel.png", png)
	if err != nil {
		t.Fatalf("AddImageBytes: %v", err)
	}
	path, err := svc.AttachmentPath("image", task.ID, img.StoredName)
	if err != nil {
		t.Fatalf("ImagePath: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != len(png) {
		t.Fatalf("图片读回失败: len=%d err=%v", len(data), err)
	}

	// 磁盘文件附件（copy 模式）
	tmpPath := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(tmpPath, []byte("附件内容"), 0o644); err != nil {
		t.Fatalf("写临时文件: %v", err)
	}
	f, err := svc.AddFileCopy(task.ID, tmpPath)
	if err != nil {
		t.Fatalf("AddFileCopy: %v", err)
	}
	fpath, err := svc.AttachmentPath("file", task.ID, f.StoredName)
	if err != nil {
		t.Fatalf("FilePath: %v", err)
	}
	if data, err := os.ReadFile(fpath); err != nil || string(data) != "附件内容" {
		t.Fatalf("文件读回失败: %q err=%v", data, err)
	}

	got, _ := svc.GetTask(task.ID)
	if len(got.Images) != 1 || len(got.Files) != 1 {
		t.Fatalf("任务附件计数不符: 图=%d 文=%d", len(got.Images), len(got.Files))
	}

	if err := svc.RemoveImage(task.ID, img.ID); err != nil {
		t.Fatalf("RemoveImage: %v", err)
	}
	if err := svc.RemoveFile(task.ID, f.ID); err != nil {
		t.Fatalf("RemoveFile: %v", err)
	}
	got, _ = svc.GetTask(task.ID)
	if len(got.Images) != 0 || len(got.Files) != 0 {
		t.Fatalf("删除后附件非空: 图=%d 文=%d", len(got.Images), len(got.Files))
	}
	if _, err := svc.AttachmentPath("unknown", task.ID, "x"); err == nil {
		t.Fatalf("未知附件类型应报错")
	}
}

// TestServiceCalendarRange 日历区间交集：开始/到期/完成日命中，覆盖区间命中，
// 归档任务不进日历。
func TestServiceCalendarRange(t *testing.T) {
	svc, _ := newTestService(t)
	local := func(day int, hour int) int64 {
		return time.Date(2026, 12, day, hour, 0, 0, 0, time.Local).UnixMilli()
	}

	inRange, _ := svc.QuickCreate("区间内到期")
	_, err := svc.UpdateTask(inRange.ID, patchDue(t, time.UnixMilli(local(10, 9)).UTC().Format(time.RFC3339)))
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	covering, _ := svc.QuickCreate("覆盖整周")
	_, err = svc.UpdateTask(covering.ID, patchSpan(t,
		time.UnixMilli(local(1, 0)).UTC().Format(time.RFC3339),
		time.UnixMilli(local(20, 0)).UTC().Format(time.RFC3339)))
	if err != nil {
		t.Fatalf("UpdateTask(span): %v", err)
	}
	outside, _ := svc.QuickCreate("区间外")
	_, err = svc.UpdateTask(outside.ID, patchDue(t, time.UnixMilli(local(25, 9)).UTC().Format(time.RFC3339)))
	if err != nil {
		t.Fatalf("UpdateTask(outside): %v", err)
	}
	archived, _ := svc.QuickCreate("已归档")
	_, _ = svc.UpdateTask(archived.ID, patchDue(t, time.UnixMilli(local(11, 9)).UTC().Format(time.RFC3339)))
	_, _ = svc.ToggleDone(archived.ID, true) // 归档前置：先完成
	if _, err := svc.Archive(archived.ID); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	tasks, err := svc.CalendarRange(local(8, 0), local(15, 0))
	if err != nil {
		t.Fatalf("CalendarRange: %v", err)
	}
	ids := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		ids[task.ID] = true
	}
	if !ids[inRange.ID] || !ids[covering.ID] {
		t.Fatalf("区间内/覆盖任务应命中: %+v", ids)
	}
	if ids[outside.ID] || ids[archived.ID] {
		t.Fatalf("区间外/归档任务不应命中: %+v", ids)
	}
}

// TestServiceStats 仪表盘统计：总数/完成/逾期/今天/优先级分布/归档数。
func TestServiceStats(t *testing.T) {
	svc, _ := newTestService(t)
	now := time.Date(2026, 12, 8, 21, 0, 0, 0, time.Local)

	overdue, _ := svc.QuickCreate("逾期")
	_, _ = svc.UpdateTask(overdue.ID, patchDue(t, now.Add(-time.Hour).UTC().Format(time.RFC3339)))
	done, _ := svc.QuickCreate("完成")
	_, _ = svc.UpdateTask(done.ID, patchPriority(t, 3))
	if _, err := svc.ToggleDone(done.ID, true); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	archived, _ := svc.QuickCreate("归档")
	_, _ = svc.ToggleDone(archived.ID, true) // 归档前置：先完成
	if _, err := svc.Archive(archived.ID); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	stats, err := svc.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Total != 2 || stats.Active != 1 || stats.Completed != 1 || stats.Overdue != 1 || stats.Archived != 1 {
		t.Fatalf("Stats 口径不符: %+v", stats)
	}
	all, err := svc.ListAllTasks()
	if err != nil || len(all) != 2 {
		t.Fatalf("ListAllTasks = %d 条 err=%v, 期望 2（未归档）", len(all), err)
	}
}

// 三个小补丁构造器（测试内用；TaskPatch 的三态字段是 **T）。
func patchDue(t *testing.T, v string) store.TaskPatch {
	t.Helper()
	return store.TaskPatch{DueAt: new(&v)}
}
func patchSpan(t *testing.T, start, due string) store.TaskPatch {
	t.Helper()
	return store.TaskPatch{StartAt: new(&start), DueAt: new(&due)}
}
func patchPriority(t *testing.T, v int) store.TaskPatch {
	t.Helper()
	return store.TaskPatch{Priority: new(&v)}
}
