// Markdown 笔记（2026-12-17，schema v19）：真实 .md 文件目录存储，GUI 与 MCP
// 共用同一份数据。默认目录 <数据目录>/notes，可在设置页切到任意本地目录
// （如已有笔记目录），切换后立即生效、无需重启。
//
// 约定：
//   - 文件夹 = 相对目录；笔记 = 扩展名为 .md 的文件（名称不含 .md）。
//   - 目录树跳过名字以 "." 开头的目录（.trash 等）与根下一级的 assets/
//     （与 AI.MD 插件图片目录约定互通，不当作文件夹展示）。
//   - 删除不是物理删除：移入 <root>/.trash/ 下保留。
//   - 不处理外部并发编辑：最后写入者胜。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	noteConfigID   = 1       // note_config 单行主键
	noteDefaultDir = "notes" // 默认目录（<数据目录>/notes）
	noteExt        = ".md"
	noteAssetsDir  = "assets"
	noteTrashDir   = ".trash"
	noteMaxNameLen = 100 // 名称最大字符数（rune）
	// NoteRootFolder 是 RenameNote 的 newFolder 特殊取值：表示移到根目录。
	// 空串一律表示「不改」，故根目录移动需哨兵区分。
	NoteRootFolder = "/"
)

// NoteEntry 是一篇笔记的元数据。
type NoteEntry struct {
	Folder  string `json:"folder"` // "" = 根；"a/b" = 子目录（/ 分隔）
	Name    string `json:"name"`   // 不含 .md
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"` // Unix 毫秒
}

// NoteTree 是笔记目录树快照。
type NoteTree struct {
	Folders []string    `json:"folders"` // 相对路径，字典序；含空文件夹
	Notes   []NoteEntry `json:"notes"`
}

// LoadNoteConfig 读取笔记存储目录配置；无行返回 ""（表示默认目录），
// 其余库错误原样上抛。
func (r *TaskRepo) LoadNoteConfig() (string, error) {
	var dir string
	err := r.db.QueryRow(`SELECT notes_dir FROM note_config WHERE id = ?`, noteConfigID).Scan(&dir)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取笔记目录配置失败: %w", err)
	}
	return strings.TrimSpace(dir), nil
}

// SaveNoteConfig 保存笔记存储目录配置。空串 = 重置为默认目录；
// 非空必须是绝对路径（相对路径无法在 GUI/MCP 两种工作目录下稳定解析）。
func (r *TaskRepo) SaveNoteConfig(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		if !filepath.IsAbs(dir) {
			return errors.New("笔记目录必须是绝对路径")
		}
		dir = filepath.Clean(dir)
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO note_config (id, notes_dir) VALUES (?, ?)
		 ON CONFLICT(id) DO UPDATE SET notes_dir = excluded.notes_dir`,
		noteConfigID, dir)
	if err != nil {
		return fmt.Errorf("保存笔记目录配置失败: %w", err)
	}
	return nil
}

// NotesDir 返回当前生效的笔记目录（配置为空则是 <数据目录>/notes），并确保
// 目录存在。
func (r *TaskRepo) NotesDir() (string, error) {
	dir, err := r.LoadNoteConfig()
	if err != nil {
		return "", err
	}
	if dir == "" {
		base, err := DataDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, noteDefaultDir)
	} else {
		dir = filepath.Clean(dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建笔记目录失败: %w", err)
	}
	return dir, nil
}

// sanitizeName 校验单级名称（笔记名或文件夹名）：去首尾空白后非空、
// 不含路径分隔符 / Windows 非法字符 / 控制字符、不以点结尾、长度受限。
func sanitizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("名称不能为空")
	}
	if name == "." || name == ".." {
		return "", errors.New("名称非法")
	}
	if strings.HasSuffix(name, ".") {
		return "", errors.New("名称不能以 . 结尾")
	}
	if utf8.RuneCountInString(name) > noteMaxNameLen {
		return "", fmt.Errorf("名称不能超过 %d 个字符", noteMaxNameLen)
	}
	for _, r := range name {
		if r < 0x20 || unicode.IsControl(r) {
			return "", errors.New("名称不能包含控制字符")
		}
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return "", errors.New(`名称不能包含 \ / : * ? " < > |`)
		}
	}
	return name, nil
}

// sanitizeFolder 校验文件夹相对路径（"" = 根），返回逐段校验后的段列表。
func sanitizeFolder(folder string) ([]string, error) {
	if folder == "" {
		return nil, nil
	}
	parts := strings.Split(folder, "/")
	segs := make([]string, 0, len(parts))
	for _, p := range parts {
		seg, err := sanitizeName(p)
		if err != nil {
			return nil, fmt.Errorf("文件夹名称非法: %w", err)
		}
		if seg != p {
			return nil, errors.New("文件夹名称不能含首尾空白")
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

// notePath 由 (folder, name) 解析笔记绝对路径并做越界复检。
func (r *TaskRepo) notePath(folder, name string) (root, cleanFolder, cleanName, path string, err error) {
	root, err = r.NotesDir()
	if err != nil {
		return "", "", "", "", err
	}
	segs, err := sanitizeFolder(folder)
	if err != nil {
		return "", "", "", "", err
	}
	cleanName, err = sanitizeName(name)
	if err != nil {
		return "", "", "", "", err
	}
	cleanFolder = strings.Join(segs, "/")
	path = filepath.Join(append(append([]string{root}, segs...), cleanName+noteExt)...)
	if !pathWithin(path, root) {
		return "", "", "", "", errors.New("笔记路径越界")
	}
	return root, cleanFolder, cleanName, path, nil
}

// folderPath 由 root + 文件夹相对路径解析目录绝对路径（逐段校验 + 越界复检）。
func folderPath(root, folder string) ([]string, string, error) {
	segs, err := sanitizeFolder(folder)
	if err != nil {
		return nil, "", err
	}
	path := filepath.Join(append([]string{root}, segs...)...)
	if path != root && !pathWithin(path, root) {
		return nil, "", errors.New("文件夹路径越界")
	}
	return segs, path, nil
}

// ListNoteTree 遍历当前笔记目录生成目录树：跳过隐藏目录（"." 开头）与
// 根下 assets/；只收 .md 文件为笔记、其余子目录为文件夹（含空文件夹）。
func (r *TaskRepo) ListNoteTree() (*NoteTree, error) {
	root, err := r.NotesDir()
	if err != nil {
		return nil, err
	}
	tree := &NoteTree{Folders: []string{}, Notes: []NoteEntry{}}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil // 单个条目读取失败不影响其余
		}
		if path == root {
			return nil
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == noteAssetsDir {
				return filepath.SkipDir
			}
			tree.Folders = append(tree.Folders, rel)
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), noteExt) {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		folder := filepath.ToSlash(filepath.Dir(rel))
		if folder == "." {
			folder = ""
		}
		tree.Notes = append(tree.Notes, NoteEntry{
			Folder:  folder,
			Name:    strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())),
			Size:    info.Size(),
			ModTime: info.ModTime().UnixMilli(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("读取笔记目录失败: %w", err)
	}
	sort.Strings(tree.Folders)
	sort.Slice(tree.Notes, func(i, j int) bool {
		if tree.Notes[i].Folder != tree.Notes[j].Folder {
			return tree.Notes[i].Folder < tree.Notes[j].Folder
		}
		return tree.Notes[i].Name < tree.Notes[j].Name
	})
	return tree, nil
}

// ReadNote 读取一篇笔记正文（UTF-8 或 GBK；无法按文本解码报错）。
func (r *TaskRepo) ReadNote(folder, name string) (string, error) {
	_, _, _, path, err := r.notePath(folder, name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取笔记失败: %w", err)
	}
	text, ok := decodeTextBytes(data)
	if !ok {
		return "", errors.New("无法按文本解码")
	}
	return text, nil
}

// SaveNote 写入一篇笔记（原样 UTF-8；同目录临时文件 + Rename 原子替换）。
// 目标文件夹不存在时自动创建。
func (r *TaskRepo) SaveNote(folder, name, content string) error {
	_, _, _, path, err := r.notePath(folder, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建笔记目录失败: %w", err)
	}
	tmp := path + ".tmp-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入笔记失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存笔记失败: %w", err)
	}
	return nil
}

// CreateNote 新建一篇笔记；已存在同名笔记报错。
func (r *TaskRepo) CreateNote(folder, name, content string) (*NoteEntry, error) {
	_, cleanFolder, cleanName, path, err := r.notePath(folder, name)
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(path); statErr == nil {
		return nil, errors.New("已存在同名笔记")
	} else if !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("检查笔记失败: %w", statErr)
	}
	if err := r.SaveNote(cleanFolder, cleanName, content); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("读取新笔记信息失败: %w", err)
	}
	return &NoteEntry{
		Folder:  cleanFolder,
		Name:    cleanName,
		Size:    info.Size(),
		ModTime: info.ModTime().UnixMilli(),
	}, nil
}

// RenameNote 重命名或移动笔记。newName 空 = 不改名；newFolder 空 = 不移动，
// newFolder 为 "/" 表示移到根目录（空串无法同时表达「不改」与根目录）。
// 目标已存在同名笔记报错；src == dst 直接返回。
func (r *TaskRepo) RenameNote(folder, name, newName, newFolder string) error {
	root, cleanFolder, cleanName, src, err := r.notePath(folder, name)
	if err != nil {
		return err
	}
	dstFolder := cleanFolder
	if newFolder == NoteRootFolder {
		dstFolder = ""
	} else if newFolder != "" {
		segs, err := sanitizeFolder(newFolder)
		if err != nil {
			return err
		}
		dstFolder = strings.Join(segs, "/")
	}
	dstName := cleanName
	if newName != "" {
		dstName, err = sanitizeName(newName)
		if err != nil {
			return err
		}
	}
	dst := filepath.Join(append(append([]string{root}, folderSegs(dstFolder)...), dstName+noteExt)...)
	if !pathWithin(dst, root) {
		return errors.New("目标路径越界")
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return errors.New("笔记不存在")
		}
		return fmt.Errorf("检查笔记失败: %w", err)
	}
	if _, err := os.Stat(dst); err == nil {
		return errors.New("目标位置已存在同名笔记")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查目标失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("创建目标目录失败: %w", err)
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("重命名笔记失败: %w", err)
	}
	return nil
}

// folderSegs 把已规范化的 / 分隔文件夹拆成路径段。
func folderSegs(folder string) []string {
	if folder == "" {
		return nil
	}
	return strings.Split(folder, "/")
}

// DeleteNote 删除笔记：移入 <root>/.trash/<folder>/<name>-<毫秒>.md（不物理删）。
func (r *TaskRepo) DeleteNote(folder, name string) error {
	root, cleanFolder, cleanName, src, err := r.notePath(folder, name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return errors.New("笔记不存在")
		}
		return fmt.Errorf("检查笔记失败: %w", err)
	}
	trashDir := filepath.Join(append([]string{root, noteTrashDir}, folderSegs(cleanFolder)...)...)
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return fmt.Errorf("创建回收目录失败: %w", err)
	}
	dst := filepath.Join(trashDir, cleanName+"-"+strconv.FormatInt(time.Now().UnixMilli(), 10)+noteExt)
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("删除笔记失败: %w", err)
	}
	return nil
}

// CreateFolder 新建文件夹。已存在同名文件夹报错。
func (r *TaskRepo) CreateFolder(folder, name string) error {
	root, err := r.NotesDir()
	if err != nil {
		return err
	}
	_, parent, err := folderPath(root, folder)
	if err != nil {
		return err
	}
	cleanName, err := sanitizeName(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("创建上级目录失败: %w", err)
	}
	dst := filepath.Join(parent, cleanName)
	if !pathWithin(dst, root) {
		return errors.New("文件夹路径越界")
	}
	if err := os.Mkdir(dst, 0o755); err != nil {
		if os.IsExist(err) {
			return errors.New("已存在同名文件夹")
		}
		return fmt.Errorf("创建文件夹失败: %w", err)
	}
	return nil
}

// RenameFolder 重命名文件夹（只改名，不换父目录）：<root>/<folder>/<name> → newName。
func (r *TaskRepo) RenameFolder(folder, name, newName string) error {
	root, err := r.NotesDir()
	if err != nil {
		return err
	}
	cleanFolder, err := sanitizeFolder(folder)
	if err != nil {
		return err
	}
	cleanName, err := sanitizeName(name)
	if err != nil {
		return err
	}
	cleanNewName, err := sanitizeName(newName)
	if err != nil {
		return err
	}
	parent := filepath.Join(append([]string{root}, cleanFolder...)...)
	src := filepath.Join(parent, cleanName)
	dst := filepath.Join(parent, cleanNewName)
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil
	}
	if info, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return errors.New("文件夹不存在")
		}
		return fmt.Errorf("检查文件夹失败: %w", err)
	} else if !info.IsDir() {
		return errors.New("目标不是文件夹")
	}
	if _, err := os.Stat(dst); err == nil {
		return errors.New("已存在同名文件夹")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查目标失败: %w", err)
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("重命名文件夹失败: %w", err)
	}
	return nil
}

// MoveFolder 移动整个文件夹（含子树）到新父目录。path 是文件夹相对路径
// （如 "a/b"），newParent 是目标父目录相对路径（"" = 根目录）。
// 禁止移动到自身或其子孙目录（会形成环）；目标下已存在同名文件夹报错。
func (r *TaskRepo) MoveFolder(path, newParent string) error {
	root, err := r.NotesDir()
	if err != nil {
		return err
	}
	segs, err := sanitizeFolder(path)
	if err != nil {
		return err
	}
	if len(segs) == 0 {
		return errors.New("不能移动根目录")
	}
	np, err := sanitizeFolder(newParent)
	if err != nil {
		return err
	}
	// 目标父目录是自身或子孙 → 移动后文件夹成了自己的子孙，路径成环
	if len(np) >= len(segs) {
		same := true
		for i := range segs {
			if np[i] != segs[i] {
				same = false
				break
			}
		}
		if same {
			return errors.New("不能移动到自身或其子文件夹")
		}
	}
	name := segs[len(segs)-1]
	src := filepath.Join(append([]string{root}, segs...)...)
	dst := filepath.Join(append(append([]string{root}, np...), name)...)
	if !pathWithin(src, root) || !pathWithin(dst, root) {
		return errors.New("文件夹路径越界")
	}
	if info, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return errors.New("文件夹不存在")
		}
		return fmt.Errorf("检查文件夹失败: %w", err)
	} else if !info.IsDir() {
		return errors.New("目标不是文件夹")
	}
	if filepath.Clean(src) == filepath.Clean(dst) {
		return nil // 原地（如拖到自身所在父目录）：无操作
	}
	if _, err := os.Stat(dst); err == nil {
		return errors.New("已存在同名文件夹")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查目标失败: %w", err)
	}
	parent := filepath.Join(append([]string{root}, np...)...)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("创建目标父目录失败: %w", err)
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("移动文件夹失败: %w", err)
	}
	return nil
}

// DeleteFolder 删除文件夹：整目录移入 <root>/.trash/<folder>/<name>-<毫秒>/。
func (r *TaskRepo) DeleteFolder(folder, name string) error {
	root, err := r.NotesDir()
	if err != nil {
		return err
	}
	cleanFolder, err := sanitizeFolder(folder)
	if err != nil {
		return err
	}
	cleanName, err := sanitizeName(name)
	if err != nil {
		return err
	}
	parent := filepath.Join(append([]string{root}, cleanFolder...)...)
	src := filepath.Join(parent, cleanName)
	if info, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return errors.New("文件夹不存在")
		}
		return fmt.Errorf("检查文件夹失败: %w", err)
	} else if !info.IsDir() {
		return errors.New("目标不是文件夹")
	}
	trashParent := filepath.Join(append([]string{root, noteTrashDir}, cleanFolder...)...)
	if err := os.MkdirAll(trashParent, 0o755); err != nil {
		return fmt.Errorf("创建回收目录失败: %w", err)
	}
	dst := filepath.Join(trashParent, cleanName+"-"+strconv.FormatInt(time.Now().UnixMilli(), 10))
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("删除文件夹失败: %w", err)
	}
	return nil
}

// SearchNotes 全文检索：名称或正文包含 query（大小写不敏感）。空 query 返回 nil。
func (r *TaskRepo) SearchNotes(query string) ([]NoteEntry, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	tree, err := r.ListNoteTree()
	if err != nil {
		return nil, err
	}
	out := make([]NoteEntry, 0, len(tree.Notes))
	for _, note := range tree.Notes {
		if strings.Contains(strings.ToLower(note.Name), q) {
			out = append(out, note)
			continue
		}
		text, err := r.ReadNote(note.Folder, note.Name)
		if err != nil {
			continue // 无法按文本解码的跳过
		}
		if strings.Contains(strings.ToLower(text), q) {
			out = append(out, note)
		}
	}
	return out, nil
}

// NoteFilePath 解析 /notefile/ 路由的相对路径为磁盘绝对路径（按 / 切段
// 逐段校验，拒绝空段 / 点段 / 反斜杠 / 控制字符 / 越界）。
func (r *TaskRepo) NoteFilePath(rel string) (string, error) {
	root, err := r.NotesDir()
	if err != nil {
		return "", err
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", errors.New("文件路径不能为空")
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "\\\x00") {
			return "", errors.New("非法的文件路径")
		}
		for _, r := range p {
			if r < 0x20 || unicode.IsControl(r) {
				return "", errors.New("非法的文件路径")
			}
		}
	}
	path := filepath.Join(append([]string{root}, parts...)...)
	if !pathWithin(path, root) {
		return "", errors.New("文件路径越界")
	}
	return path, nil
}

// SaveNoteAsset 把粘贴 / 拖入的图片字节写入笔记根目录下的 assets/（与 AI.MD
// 插件的图片目录约定互通，目录树不展示它），返回相对笔记根目录的路径
// （"assets/<文件名>"），供 Markdown 图片引用。只接受 png/jpeg/gif（复用
// sniffImage），单文件上限 50 MiB；文件名用 原名-时间戳 避免冲突。
func (r *TaskRepo) SaveNoteAsset(name string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("图片内容为空")
	}
	if len(data) > 50<<20 {
		return "", errors.New("图片超过 50 MiB 上限")
	}
	_, ext, err := sniffImage(data)
	if err != nil {
		return "", err
	}
	root, err := r.NotesDir()
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	safe, err := sanitizeName(base)
	if err != nil {
		safe = "image"
	}
	dir := filepath.Join(root, noteAssetsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建图片目录失败: %w", err)
	}
	filename := fmt.Sprintf("%s-%d%s", safe, time.Now().UnixNano(), ext)
	if err := os.WriteFile(filepath.Join(dir, filename), data, 0o644); err != nil {
		return "", fmt.Errorf("写入图片失败: %w", err)
	}
	return noteAssetsDir + "/" + filename, nil
}
