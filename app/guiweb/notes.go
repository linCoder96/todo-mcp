// Markdown 笔记（2026-12-17）：GUI 绑定层，薄封装 store.Note* 方法。
// 笔记数据是真实 .md 文件目录（默认 <数据目录>/notes，可在设置页切换），
// GUI 与 MCP 共用同一份数据。
package guiweb

import (
	"os/exec"

	"todo-mcp/app/store"
)

// NoteConfigInfo 设置页展示的笔记目录概况。
type NoteConfigInfo struct {
	Dir       string `json:"dir"`       // 当前生效的笔记目录绝对路径
	NoteCount int    `json:"noteCount"` // 当前目录下 .md 笔记数量
}

// NoteTree 返回笔记目录树（文件夹 + 笔记元数据）。
func (s *TaskService) NoteTree() (*store.NoteTree, error) {
	return s.repo.ListNoteTree()
}

// NoteRead 读取一篇笔记正文。
func (s *TaskService) NoteRead(folder, name string) (string, error) {
	return s.repo.ReadNote(folder, name)
}

// NoteSave 保存一篇笔记（自动保存高频路径：不广播 tasks:changed，避免
// 每个键入周期触发各窗口全量刷新）。
func (s *TaskService) NoteSave(folder, name, content string) error {
	return s.repo.SaveNote(folder, name, content)
}

// NoteCreate 新建笔记；已存在同名笔记报错。
func (s *TaskService) NoteCreate(folder, name, content string) (*store.NoteEntry, error) {
	entry, err := s.repo.CreateNote(folder, name, content)
	if err != nil {
		return nil, err
	}
	s.changed()
	return entry, nil
}

// NoteRename 重命名/移动笔记。newName 空 = 不改名；newFolder 空 = 不移动，
// "/" 表示移到根目录。
func (s *TaskService) NoteRename(folder, name, newName, newFolder string) error {
	if err := s.repo.RenameNote(folder, name, newName, newFolder); err != nil {
		return err
	}
	s.changed()
	return nil
}

// NoteDelete 删除笔记（移入 .trash/，不物理删除）。
func (s *TaskService) NoteDelete(folder, name string) error {
	if err := s.repo.DeleteNote(folder, name); err != nil {
		return err
	}
	s.changed()
	return nil
}

// NoteFolderCreate 新建文件夹。
func (s *TaskService) NoteFolderCreate(folder, name string) error {
	if err := s.repo.CreateFolder(folder, name); err != nil {
		return err
	}
	s.changed()
	return nil
}

// NoteFolderMove 移动文件夹（含子树）到新父目录。path 是文件夹相对路径
// （如 "a/b"），newParent 是目标父目录（"" = 根目录）。
func (s *TaskService) NoteFolderMove(path, newParent string) error {
	return s.repo.MoveFolder(path, newParent)
}

// NoteFolderRename 重命名文件夹。
func (s *TaskService) NoteFolderRename(folder, name, newName string) error {
	if err := s.repo.RenameFolder(folder, name, newName); err != nil {
		return err
	}
	s.changed()
	return nil
}

// NoteFolderDelete 删除文件夹（整目录移入 .trash/）。
func (s *TaskService) NoteFolderDelete(folder, name string) error {
	if err := s.repo.DeleteFolder(folder, name); err != nil {
		return err
	}
	s.changed()
	return nil
}

// NoteSearch 全文检索笔记（名称或正文，大小写不敏感）。
func (s *TaskService) NoteSearch(query string) ([]store.NoteEntry, error) {
	entries, err := s.repo.SearchNotes(query)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []store.NoteEntry{}
	}
	return entries, nil
}

// NoteConfigInfo 返回当前笔记目录与笔记数量（设置页展示）。
func (s *TaskService) NoteConfigInfo() (*NoteConfigInfo, error) {
	dir, err := s.repo.NotesDir()
	if err != nil {
		return nil, err
	}
	tree, err := s.repo.ListNoteTree()
	if err != nil {
		return nil, err
	}
	return &NoteConfigInfo{Dir: dir, NoteCount: len(tree.Notes)}, nil
}

// NoteSetDir 切换笔记目录（空串重置为默认目录；非空须绝对路径）。
func (s *TaskService) NoteSetDir(dir string) error {
	if err := s.repo.SaveNoteConfig(dir); err != nil {
		return err
	}
	s.changed()
	return nil
}

// OpenNotesDir 用资源管理器打开当前笔记目录。
func (s *TaskService) OpenNotesDir() (string, error) {
	dir, err := s.repo.NotesDir()
	if err != nil {
		return "", err
	}
	if err := exec.Command("explorer", dir).Start(); err != nil {
		return dir, err
	}
	return dir, nil
}

// NoteFilePath 把 /notefile/ 路由的相对路径解析为磁盘绝对路径。
func (s *TaskService) NoteFilePath(rel string) (string, error) {
	return s.repo.NoteFilePath(rel)
}

// NoteUploadAsset 把剪贴板粘贴 / 拖放的图片字节存入笔记目录 assets/，
// 返回相对笔记根目录的路径（"assets/<文件名>"）。属自动保存链路，不广播。
func (s *TaskService) NoteUploadAsset(name string, data []byte) (string, error) {
	return s.repo.SaveNoteAsset(name, data)
}
