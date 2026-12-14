// 数据存放位置测试（2026-12-14）：指针读写 + 快照拷贝 + 采用已有库。
// 全部重定向 APPDATA/XDG_CONFIG_HOME 到临时目录，不碰真实数据。
package store

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

// isolateConfig 把用户配置目录重定向到临时目录（DefaultDataDir 的锚点）。
func isolateConfig(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("APPDATA", cfg)         // Windows
	t.Setenv("XDG_CONFIG_HOME", cfg) // Linux
	t.Setenv("HOME", cfg)            // macOS（os.UserConfigDir 取 $HOME/Library/...）
	if err := SetDataLocation(""); err != nil {
		t.Fatalf("清理存储位置指针失败: %v", err)
	}
	t.Cleanup(func() { _ = SetDataLocation("") })
	return cfg
}

func TestDataLocationPointer(t *testing.T) {
	isolateConfig(t)
	def, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("默认数据目录失败: %v", err)
	}
	if got, err := DataDir(); err != nil || got != def {
		t.Fatalf("未配置时应为默认目录: %q %v", got, err)
	}

	custom := filepath.Join(t.TempDir(), "我的待办数据")
	if err := SetDataLocation(custom); err != nil {
		t.Fatalf("写入自定义位置失败: %v", err)
	}
	if got, err := DataDir(); err != nil || got != custom {
		t.Fatalf("应使用自定义目录: %q %v", got, err)
	}
	if got, err := resolveDBPath(); err != nil || got != filepath.Join(custom, "todo.db") {
		t.Fatalf("数据库路径应跟随自定义目录: %q %v", got, err)
	}
	// 指针文件在默认目录（搬家后仍能定位）
	if _, err := os.Stat(filepath.Join(def, storageLocationFileName)); err != nil {
		t.Fatalf("指针文件应位于默认目录: %v", err)
	}

	// 再次改到另一个自定义目录：指针文件被覆盖而非报错
	other := filepath.Join(t.TempDir(), "另一个位置")
	if err := SetDataLocation(other); err != nil {
		t.Fatalf("覆盖自定义位置失败: %v", err)
	}
	if got, _ := DataDir(); got != other {
		t.Fatalf("应切换到新自定义目录: %q", got)
	}

	// 指回默认目录 = 清除指针
	if err := SetDataLocation(def); err != nil {
		t.Fatalf("指回默认目录失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(def, storageLocationFileName)); !os.IsNotExist(err) {
		t.Fatalf("指回默认目录后指针文件应被移除: %v", err)
	}
	if got, _ := DataDir(); got != def {
		t.Fatalf("应回到默认目录: %q", got)
	}
}

func TestInspectStorageDir(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	st, err := InspectStorageDir(dir)
	if err != nil || !st.Exists || !st.Empty || st.HasDatabase {
		t.Fatalf("空目录探测不对: %+v %v", st, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "todo.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, _ = InspectStorageDir(dir)
	if !st.HasDatabase || st.Empty {
		t.Fatalf("已有库应被识别: %+v", st)
	}
	missing := filepath.Join(dir, "not-yet")
	st, err = InspectStorageDir(missing)
	if err != nil || st.Exists || !st.Empty {
		t.Fatalf("不存在的目录按可使用处理: %+v %v", st, err)
	}
}

func TestSwitchStorageCopiesData(t *testing.T) {
	isolateConfig(t)
	src := t.TempDir()
	db, err := OpenAt(filepath.Join(src, "todo.db"))
	if err != nil {
		t.Fatalf("打开源库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := NewTaskRepo(db)

	task, err := repo.Create(TaskInput{Title: "搬家后还在"})
	if err != nil {
		t.Fatalf("建任务失败: %v", err)
	}
	// 1x1 透明 PNG（附件层按内容嗅探格式）
	pngData, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if _, err := repo.AddImageBytes(task.ID, "a.png", pngData); err != nil {
		t.Fatalf("加图片失败: %v", err)
	}
	if _, err := repo.AddFileBytes(task.ID, "a.txt", []byte("FILE-DATA")); err != nil {
		t.Fatalf("加文件失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(src, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "skills", "我的技能.md"), []byte("规则"), 0o644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "新位置")
	info, err := repo.SwitchStorage(dst, false)
	if err != nil {
		t.Fatalf("切换存储位置失败: %v", err)
	}
	if !info.Custom || info.Dir != dst {
		t.Fatalf("切换结果不对: %+v", info)
	}
	if got, _ := DataDir(); got != dst {
		t.Fatalf("DataDir 应指向新位置: %q", got)
	}

	// 新库数据完整（VACUUM INTO 快照）
	newDB, err := OpenAt(filepath.Join(dst, "todo.db"))
	if err != nil {
		t.Fatalf("打开新库失败: %v", err)
	}
	defer newDB.Close()
	newRepo := NewTaskRepo(newDB)
	got, err := newRepo.Get(task.ID)
	if err != nil || got.Title != "搬家后还在" {
		t.Fatalf("新库任务缺失: %+v %v", got, err)
	}
	// 附件与技能目录跟着复制
	images, _ := newRepo.ListImages(task.ID)
	if len(images) != 1 || images[0].FileName != "a.png" {
		t.Fatalf("图片元数据未迁移: %+v", images)
	}
	files, _ := newRepo.ListFiles(task.ID)
	if len(files) != 1 || files[0].FileName != "a.txt" {
		t.Fatalf("文件元数据未迁移: %+v", files)
	}
	imgPath, err := newRepo.ImagePath(task.ID, images[0].StoredName)
	if err != nil {
		t.Fatalf("推导新图片路径失败: %v", err)
	}
	if data, err := os.ReadFile(imgPath); err != nil || !bytes.Equal(data, pngData) {
		t.Fatalf("图片文件未复制: %v %d bytes", err, len(data))
	}
	if data, err := os.ReadFile(filepath.Join(dst, "skills", "我的技能.md")); err != nil || string(data) != "规则" {
		t.Fatalf("技能文件未复制: %v %q", err, data)
	}
	// 原位置数据保留（拷贝而非移动）
	if _, err := os.Stat(filepath.Join(src, "todo.db")); err != nil {
		t.Fatalf("原位置数据应保留: %v", err)
	}
}

func TestSwitchStorageRejectsNonEmptyAndAdoptsExisting(t *testing.T) {
	isolateConfig(t)
	src := t.TempDir()
	db, err := OpenAt(filepath.Join(src, "todo.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := NewTaskRepo(db)

	// 非空目录：复制模式拒绝
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SwitchStorage(nonEmpty, false); err == nil {
		t.Fatal("非空目录应拒绝复制")
	}

	// 已有 todo.db 的目录：采用模式直接切换，不拷贝当前数据
	backup := t.TempDir()
	bdb, err := OpenAt(filepath.Join(backup, "todo.db"))
	if err != nil {
		t.Fatal(err)
	}
	brepo := NewTaskRepo(bdb)
	oldTask, err := brepo.Create(TaskInput{Title: "备份里的旧任务"})
	if err != nil {
		t.Fatal(err)
	}
	_ = bdb.Close()

	info, err := repo.SwitchStorage(backup, true)
	if err != nil {
		t.Fatalf("采用已有库失败: %v", err)
	}
	if info.Dir != backup {
		t.Fatalf("应采用目标目录: %+v", info)
	}
	adb, err := OpenAt(filepath.Join(backup, "todo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer adb.Close()
	got, err := NewTaskRepo(adb).Get(oldTask.ID)
	if err != nil || got.Title != "备份里的旧任务" {
		t.Fatalf("应采用的是备份库数据: %+v %v", got, err)
	}

	// 采用模式要求目标真的有 todo.db
	empty := t.TempDir()
	if _, err := repo.SwitchStorage(empty, true); err == nil {
		t.Fatal("空目录不应允许采用")
	}
}
