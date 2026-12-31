// Markdown 笔记存储测试（2026-12-17）：临时数据目录 + 临时库，验证目录树、
// 读写、重命名/移动/删除（.trash）、文件夹操作、全文检索、路径与名称校验、GBK 解码。
package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func newNoteRepo(t *testing.T) *TaskRepo {
	t.Helper()
	isolateConfig(t)
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewTaskRepo(db)
}

func TestNotesDefaultDirAndConfig(t *testing.T) {
	repo := newNoteRepo(t)

	// 配置空 → 默认目录 <数据目录>/notes，且自动创建
	dir, err := repo.NotesDir()
	if err != nil {
		t.Fatalf("读取默认笔记目录失败: %v", err)
	}
	base, err := DataDir()
	if err != nil {
		t.Fatalf("读取数据目录失败: %v", err)
	}
	if want := filepath.Join(base, "notes"); dir != want {
		t.Fatalf("默认笔记目录应为 %s，实际 %s", want, dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("默认笔记目录未创建: %v", err)
	}
	if cfg, err := repo.LoadNoteConfig(); err != nil || cfg != "" {
		t.Fatalf("初始配置应为空串，实际 %q err=%v", cfg, err)
	}

	// 相对路径拒绝
	if err := repo.SaveNoteConfig("relative/notes"); err == nil {
		t.Fatalf("相对路径应报错")
	}

	// 自定义绝对路径
	custom := filepath.Join(t.TempDir(), "我的笔记")
	if err := repo.SaveNoteConfig(custom); err != nil {
		t.Fatalf("保存自定义目录失败: %v", err)
	}
	if got, err := repo.NotesDir(); err != nil || got != filepath.Clean(custom) {
		t.Fatalf("自定义目录未生效: got=%q err=%v", got, err)
	}
	// 重置回默认
	if err := repo.SaveNoteConfig(""); err != nil {
		t.Fatalf("重置默认目录失败: %v", err)
	}
	if got, _ := repo.LoadNoteConfig(); got != "" {
		t.Fatalf("重置后配置应为空串，实际 %q", got)
	}
}

func TestNoteFileOpsAndTree(t *testing.T) {
	repo := newNoteRepo(t)

	// 新建 + 重复报错 + 读取
	entry, err := repo.CreateNote("", "第一篇", "# 标题\n正文")
	if err != nil {
		t.Fatalf("新建笔记失败: %v", err)
	}
	if entry.Folder != "" || entry.Name != "第一篇" || entry.Size == 0 {
		t.Fatalf("新建返回元数据不对: %+v", entry)
	}
	if _, err := repo.CreateNote("", "第一篇", "重复"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("重复新建应报已存在，实际 %v", err)
	}
	content, err := repo.ReadNote("", "第一篇")
	if err != nil || content != "# 标题\n正文" {
		t.Fatalf("读取不一致: %q err=%v", content, err)
	}

	// 覆盖保存
	if err := repo.SaveNote("", "第一篇", "# 新标题\n正文 v2"); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if content, _ := repo.ReadNote("", "第一篇"); content != "# 新标题\n正文 v2" {
		t.Fatalf("覆盖后内容不对: %q", content)
	}
	// 空内容笔记可读回空串（新建即空的场景，不能被判成二进制）
	if _, err := repo.CreateNote("", "空白笔记", ""); err != nil {
		t.Fatalf("新建空笔记失败: %v", err)
	}
	if text, err := repo.ReadNote("", "空白笔记"); err != nil || text != "" {
		t.Fatalf("空笔记读取应得空串: %q err=%v", text, err)
	}

	// 子目录笔记 + 隐藏目录与 assets 不入树
	if err := repo.SaveNote("工作/周报", "第二篇", "周报内容"); err != nil {
		t.Fatalf("保存子目录笔记失败: %v", err)
	}
	root, err := repo.NotesDir()
	if err != nil {
		t.Fatalf("读取笔记根目录失败: %v", err)
	}
	for _, rel := range []string{".hidden/x.md", ".trash/old.md", "assets/a.png"} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("造目录失败: %v", err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("造文件失败: %v", err)
		}
	}
	// 非 .md 文件忽略
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), []byte("txt"), 0o644); err != nil {
		t.Fatalf("写 txt 失败: %v", err)
	}
	tree, err := repo.ListNoteTree()
	if err != nil {
		t.Fatalf("列树失败: %v", err)
	}
	if len(tree.Notes) != 3 {
		t.Fatalf("应有 3 篇笔记，实际 %+v", tree.Notes)
	}
	foundFolder := map[string]bool{}
	for _, f := range tree.Folders {
		foundFolder[f] = true
	}
	if !foundFolder["工作"] || !foundFolder["工作/周报"] {
		t.Fatalf("文件夹应含 工作 与 工作/周报，实际 %v", tree.Folders)
	}
	for f := range foundFolder {
		if f == "assets" || strings.HasPrefix(f, ".hidden") || strings.HasPrefix(f, ".trash") {
			t.Fatalf("不应出现 %q", f)
		}
	}
	// 文件夹字典序
	if tree.Folders[0] > tree.Folders[len(tree.Folders)-1] {
		t.Fatalf("文件夹应字典序: %v", tree.Folders)
	}
}

func TestNoteRenameMoveDelete(t *testing.T) {
	repo := newNoteRepo(t)
	if err := repo.SaveNote("a", "旧名", "内容"); err != nil {
		t.Fatalf("准备笔记失败: %v", err)
	}

	// 仅改名
	if err := repo.RenameNote("a", "旧名", "新名", ""); err != nil {
		t.Fatalf("改名失败: %v", err)
	}
	if _, err := repo.ReadNote("a", "新名"); err != nil {
		t.Fatalf("改名后读取失败: %v", err)
	}
	if _, err := repo.ReadNote("a", "旧名"); err == nil {
		t.Fatalf("旧名应已不存在")
	}
	// 目标已存在报错
	if err := repo.SaveNote("a", "另一篇", "x"); err != nil {
		t.Fatalf("准备第二篇失败: %v", err)
	}
	if err := repo.RenameNote("a", "新名", "另一篇", ""); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("冲突改名应报错，实际 %v", err)
	}
	// 改名 + 移动目录
	if err := repo.RenameNote("a", "新名", "移动后", "b/c"); err != nil {
		t.Fatalf("移动失败: %v", err)
	}
	if content, err := repo.ReadNote("b/c", "移动后"); err != nil || content != "内容" {
		t.Fatalf("移动后内容不对: %q err=%v", content, err)
	}
	// 移到根目录（哨兵 "/"）
	if err := repo.RenameNote("b/c", "移动后", "", NoteRootFolder); err != nil {
		t.Fatalf("移到根目录失败: %v", err)
	}
	if _, err := repo.ReadNote("", "移动后"); err != nil {
		t.Fatalf("根目录读取失败: %v", err)
	}
	// 移动后原目录仍在（空文件夹保留）：删除空文件夹 b/c、b
	// 删除笔记 → 移入 .trash/
	if err := repo.DeleteNote("", "移动后"); err != nil {
		t.Fatalf("删除笔记失败: %v", err)
	}
	root, _ := repo.NotesDir()
	trash := filepath.Join(root, noteTrashDir)
	entries, err := os.ReadDir(trash)
	if err != nil || len(entries) == 0 {
		t.Fatalf("删除后 .trash/ 应有文件: entries=%v err=%v", entries, err)
	}
	if _, err := repo.ReadNote("", "移动后"); err == nil {
		t.Fatalf("删除后应读不到")
	}
}

func TestMoveFolder(t *testing.T) {
	repo := newNoteRepo(t)

	// 造树：a/ 下 b/（含笔记 x.md 与空子目录 c/），另有 top/ 与 root 笔记
	if err := repo.CreateFolder("", "a"); err != nil {
		t.Fatalf("建 a 失败: %v", err)
	}
	if err := repo.CreateFolder("a", "b"); err != nil {
		t.Fatalf("建 a/b 失败: %v", err)
	}
	if err := repo.CreateFolder("a/b", "c"); err != nil {
		t.Fatalf("建 a/b/c 失败: %v", err)
	}
	if err := repo.CreateFolder("", "top"); err != nil {
		t.Fatalf("建 top 失败: %v", err)
	}
	if _, err := repo.CreateNote("a/b", "x", "# x"); err != nil {
		t.Fatalf("写 a/b/x.md 失败: %v", err)
	}
	if _, err := repo.CreateNote("", "root", "# root"); err != nil {
		t.Fatalf("写根笔记失败: %v", err)
	}

	// ① 移动 a/b → top/：子树笔记与空子目录 c/ 一并迁走
	if err := repo.MoveFolder("a/b", "top"); err != nil {
		t.Fatalf("移动 a/b 到 top 失败: %v", err)
	}
	tree, err := repo.ListNoteTree()
	if err != nil {
		t.Fatalf("读树失败: %v", err)
	}
	if !contains(tree.Folders, "top/b") || !contains(tree.Folders, "top/b/c") {
		t.Fatalf("移动后子树路径不对: %+v", tree.Folders)
	}
	if contains(tree.Folders, "a/b") || contains(tree.Folders, "a/b/c") {
		t.Fatalf("原路径应消失: %+v", tree.Folders)
	}
	content, err := repo.ReadNote("top/b", "x")
	if err != nil || !strings.Contains(content, "# x") {
		t.Fatalf("移动后笔记读不到: %v %q", err, content)
	}

	// ② 移到根目录
	if err := repo.MoveFolder("top/b", ""); err != nil {
		t.Fatalf("移到根目录失败: %v", err)
	}
	tree, _ = repo.ListNoteTree()
	if !contains(tree.Folders, "b") || !contains(tree.Folders, "b/c") {
		t.Fatalf("移到根后路径不对: %+v", tree.Folders)
	}

	// ②' 原地移动（如拖到自身所在父目录）= 无操作成功
	if err := repo.MoveFolder("b", ""); err != nil {
		t.Fatalf("原地移动应无操作成功，实际 %v", err)
	}
	if err := repo.MoveFolder("b", "b"); err == nil {
		t.Fatalf("移到自身仍应报错")
	}

	// ③ 非法目标：自身、子孙、根目录、不存在
	cases := []struct {
		name, path, parent string
	}{
		{"移到自身", "b", "b"},
		{"移到子孙", "b", "b/c"},
		{"移根目录", "", ""},
		{"源不存在", "nope", ""},
	}
	for _, c := range cases {
		if err := repo.MoveFolder(c.path, c.parent); err == nil {
			t.Fatalf("%s 应报错", c.name)
		}
	}

	// ④ 同名目标：根与 top 下各有一个 dup，把根 dup 移到 top → 报已存在同名
	if err := repo.CreateFolder("", "dup"); err != nil {
		t.Fatalf("建根 dup 失败: %v", err)
	}
	if err := repo.CreateFolder("top", "dup"); err != nil {
		t.Fatalf("建 top/dup 失败: %v", err)
	}
	if err := repo.MoveFolder("dup", "top"); err == nil || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("同名目标应报已存在，实际 %v", err)
	}
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

func TestNoteFolderOps(t *testing.T) {
	repo := newNoteRepo(t)

	if err := repo.CreateFolder("", "资料"); err != nil {
		t.Fatalf("新建文件夹失败: %v", err)
	}
	if err := repo.CreateFolder("", "资料"); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("重复新建文件夹应报错，实际 %v", err)
	}
	if err := repo.CreateFolder("资料", "子目录"); err != nil {
		t.Fatalf("新建子文件夹失败: %v", err)
	}
	if err := repo.SaveNote("资料/子目录", "笔记A", "A"); err != nil {
		t.Fatalf("在子文件夹写笔记失败: %v", err)
	}
	// 重命名文件夹
	if err := repo.RenameFolder("资料", "子目录", "改名后"); err != nil {
		t.Fatalf("重命名文件夹失败: %v", err)
	}
	if content, err := repo.ReadNote("资料/改名后", "笔记A"); err != nil || content != "A" {
		t.Fatalf("重命名文件夹后读取失败: %q err=%v", content, err)
	}
	// 删除文件夹 → 整目录进 .trash/
	if err := repo.DeleteFolder("资料", "改名后"); err != nil {
		t.Fatalf("删除文件夹失败: %v", err)
	}
	if _, err := repo.ReadNote("资料/改名后", "笔记A"); err == nil {
		t.Fatalf("删除文件夹后应读不到")
	}
	root, _ := repo.NotesDir()
	trashParent := filepath.Join(root, noteTrashDir, "资料")
	entries, err := os.ReadDir(trashParent)
	if err != nil || len(entries) == 0 {
		t.Fatalf("文件夹应移入 .trash/资料: entries=%v err=%v", entries, err)
	}
}

func TestNoteSearch(t *testing.T) {
	repo := newNoteRepo(t)
	if err := repo.SaveNote("", "Alpha", "hello World"); err != nil {
		t.Fatalf("准备笔记失败: %v", err)
	}
	if err := repo.SaveNote("sub", "中文标题", "内容含关键字"); err != nil {
		t.Fatalf("准备笔记失败: %v", err)
	}
	if got, err := repo.SearchNotes("   "); err != nil || got != nil {
		t.Fatalf("空检索应返回 nil，实际 %v err=%v", got, err)
	}
	// 按名称（大小写不敏感）
	got, err := repo.SearchNotes("alpha")
	if err != nil || len(got) != 1 || got[0].Name != "Alpha" {
		t.Fatalf("按名称检索命中不对: %+v err=%v", got, err)
	}
	// 按正文
	got, err = repo.SearchNotes("WORLD")
	if err != nil || len(got) != 1 || got[0].Name != "Alpha" {
		t.Fatalf("按正文检索命中不对: %+v err=%v", got, err)
	}
	// 中文正文
	got, err = repo.SearchNotes("关键字")
	if err != nil || len(got) != 1 || got[0].Folder != "sub" {
		t.Fatalf("中文正文检索命中不对: %+v err=%v", got, err)
	}
	// 无命中
	if got, err := repo.SearchNotes("不存在的词"); err != nil || len(got) != 0 {
		t.Fatalf("无命中应返回空，实际 %+v err=%v", got, err)
	}
}

func TestNoteSanitizeAndPathValidation(t *testing.T) {
	repo := newNoteRepo(t)
	badNames := []string{"", "  ", ".", "..", "a/b", `a\b`, "a:b", "a*b", "a?b", `a"b`, "a<b", "a>b", "a|b", "a\x01b", "末尾.", strings.Repeat("长", 101)}
	for _, name := range badNames {
		if _, err := repo.CreateNote("", name, ""); err == nil {
			t.Fatalf("非法名称 %q 应被拒绝", name)
		}
	}
	if _, err := repo.CreateNote("../越界", "笔记", ""); err == nil {
		t.Fatalf("越界文件夹应被拒绝")
	}
	if _, err := repo.CreateNote("a//b", "笔记", ""); err == nil {
		t.Fatalf("空文件夹段应被拒绝")
	}

	// NoteFilePath：越界/空段/点段/反斜杠拒绝
	for _, rel := range []string{"", ".", "..", "../../x.md", "a//b.png", "a/../b", `a\b`, "a/./b"} {
		if _, err := repo.NoteFilePath(rel); err == nil {
			t.Fatalf("非法相对路径 %q 应被拒绝", rel)
		}
	}
	root, _ := repo.NotesDir()
	if p, err := repo.NoteFilePath("assets/a.png"); err != nil || p != filepath.Join(root, "assets", "a.png") {
		t.Fatalf("assets 路径解析不对: %q err=%v", p, err)
	}
	if p, err := repo.NoteFilePath("a/b/c.md"); err != nil || p != filepath.Join(root, "a", "b", "c.md") {
		t.Fatalf("多级路径解析不对: %q err=%v", p, err)
	}
}

func TestNoteReadGBK(t *testing.T) {
	repo := newNoteRepo(t)
	root, _ := repo.NotesDir()
	encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("# 中文标题\n正文内容"))
	if err != nil {
		t.Fatalf("GBK 编码失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "gbk.md"), encoded, 0o644); err != nil {
		t.Fatalf("写 GBK 文件失败: %v", err)
	}
	content, err := repo.ReadNote("", "gbk")
	if err != nil {
		t.Fatalf("读取 GBK 笔记失败: %v", err)
	}
	if content != "# 中文标题\n正文内容" {
		t.Fatalf("GBK 解码结果不对: %q", content)
	}
}

func TestNoteSaveAsset(t *testing.T) {
	repo := newNoteRepo(t)
	// PNG 魔数前缀即可被 http.DetectContentType 识别为 image/png
	png := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("fake-body")...)
	rel, err := repo.SaveNoteAsset("截图.png", png)
	if err != nil {
		t.Fatalf("保存图片失败: %v", err)
	}
	if !strings.HasPrefix(rel, "assets/") || !strings.HasSuffix(rel, ".png") {
		t.Fatalf("返回相对路径不对: %q", rel)
	}
	root, _ := repo.NotesDir()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || string(got) != string(png) {
		t.Fatalf("图片内容不一致: err=%v", err)
	}
	if _, err := repo.SaveNoteAsset("x.png", []byte("not-an-image")); err == nil {
		t.Fatalf("非图片应被拒绝")
	}
}
