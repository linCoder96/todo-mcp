// 笔记绑定层测试：临时库 + 临时数据目录，覆盖目录切换、新建/保存/读取/删除、
// 目录树与笔记计数。
package guiweb

import (
	"os"
	"path/filepath"
	"testing"

	"todo-mcp/app/store"
)

func isolateNotesEnv(t *testing.T) {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("APPDATA", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	if err := store.SetDataLocation(""); err != nil {
		t.Fatalf("清理存储位置指针失败: %v", err)
	}
	t.Cleanup(func() { _ = store.SetDataLocation("") })
}

func TestNoteServiceRoundTrip(t *testing.T) {
	isolateNotesEnv(t)
	svc, _ := newTestService(t)

	info, err := svc.NoteConfigInfo()
	if err != nil {
		t.Fatalf("读取笔记配置失败: %v", err)
	}
	base, err := store.DataDir()
	if err != nil {
		t.Fatalf("读取数据目录失败: %v", err)
	}
	if info.Dir != filepath.Join(base, "notes") || info.NoteCount != 0 {
		t.Fatalf("默认笔记配置不对: %+v", info)
	}

	// 切换笔记目录
	custom := filepath.Join(t.TempDir(), "notes2")
	if err := svc.NoteSetDir(custom); err != nil {
		t.Fatalf("切换笔记目录失败: %v", err)
	}
	if err := svc.NoteSetDir("relative"); err == nil {
		t.Fatalf("相对路径应被拒绝")
	}
	info, err = svc.NoteConfigInfo()
	if err != nil || info.Dir != filepath.Clean(custom) {
		t.Fatalf("切换后目录不对: %+v err=%v", info, err)
	}

	// 新建、保存、读取
	entry, err := svc.NoteCreate("", "测试笔记", "# 标题")
	if err != nil || entry.Name != "测试笔记" {
		t.Fatalf("新建笔记失败: %+v err=%v", entry, err)
	}
	if err := svc.NoteSave("", "测试笔记", "# 标题\n正文"); err != nil {
		t.Fatalf("保存笔记失败: %v", err)
	}
	content, err := svc.NoteRead("", "测试笔记")
	if err != nil || content != "# 标题\n正文" {
		t.Fatalf("读取笔记不一致: %q err=%v", content, err)
	}
	tree, err := svc.NoteTree()
	if err != nil || len(tree.Notes) != 1 {
		t.Fatalf("目录树不对: %+v err=%v", tree, err)
	}
	info, err = svc.NoteConfigInfo()
	if err != nil || info.NoteCount != 1 {
		t.Fatalf("笔记计数应为 1: %+v err=%v", info, err)
	}

	// 重命名（真实文件改名）
	if err := svc.NoteRename("", "测试笔记", "改名后", ""); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(custom, "改名后.md")); err != nil {
		t.Fatalf("磁盘未出现改名后的文件: %v", err)
	}

	// 文件夹操作
	if err := svc.NoteFolderCreate("", "资料"); err != nil {
		t.Fatalf("新建文件夹失败: %v", err)
	}
	if err := svc.NoteFolderRename("", "资料", "归档"); err != nil {
		t.Fatalf("重命名文件夹失败: %v", err)
	}

	// 搜索
	results, err := svc.NoteSearch("正文")
	if err != nil || len(results) != 1 || results[0].Name != "改名后" {
		t.Fatalf("搜索结果不对: %+v err=%v", results, err)
	}
	if empty, err := svc.NoteSearch("无此词"); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("无命中应返回空数组: %#v err=%v", empty, err)
	}

	// 路径解析
	if p, err := svc.NoteFilePath("改名后.md"); err != nil || p != filepath.Join(custom, "改名后.md") {
		t.Fatalf("NoteFilePath 不对: %q err=%v", p, err)
	}
	if _, err := svc.NoteFilePath("../x.md"); err == nil {
		t.Fatalf("越界路径应报错")
	}

	// 删除（移入 .trash/）
	if err := svc.NoteDelete("", "改名后"); err != nil {
		t.Fatalf("删除笔记失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(custom, "改名后.md")); !os.IsNotExist(err) {
		t.Fatalf("删除后原文件应不存在: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(custom, ".trash")); err != nil || len(entries) == 0 {
		t.Fatalf("删除后 .trash/ 应有文件: %v err=%v", entries, err)
	}
}
