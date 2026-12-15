// 数据存放位置（2026-12-14）：默认 %APPDATA%\todo-mcp，可在设置页改为任意
// 本地目录（数据库、图片、文件附件、归档文档、AI 技能一起搬走）。
//
// 指针文件固定放在默认目录的 location.json（只存一行 JSON），因此搬家后
// 默认目录始终能被定位到；GUI 与 MCP 两个进程读同一个指针，解析结果一致。
// 搬家采用「快照 + 拷贝」：VACUUM INTO 生成一致性快照（WAL 未落盘的数据也包含），
// 旁路目录逐个复制；原位置数据保留（用户可自行删除），不做破坏性移动。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// storageLocationFileName 指针文件名（位于默认数据目录）。
const storageLocationFileName = "location.json"

// storageLocation 是 location.json 的形状；空 data_dir = 使用默认位置。
type storageLocation struct {
	DataDir string `json:"data_dir"`
}

func storageLocationPath() (string, error) {
	def, err := DefaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(def, storageLocationFileName), nil
}

// configuredDataDir 读取用户配置的数据目录；未配置返回空串。
// 配置损坏或路径非法时返回错误（不静默回退：避免两个进程各写一份库）。
func configuredDataDir() (string, error) {
	path, err := storageLocationPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取存储位置配置失败: %w", err)
	}
	var cfg storageLocation
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("存储位置配置损坏（%s）: %w", path, err)
	}
	dir := strings.TrimSpace(cfg.DataDir)
	if dir == "" {
		return "", nil
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("存储位置配置不是绝对路径（%s）", dir)
	}
	return filepath.Clean(dir), nil
}

// SetDataLocation 写入数据位置指针（原子写）。dir 为空 = 回默认位置。
// 不拷贝数据、不删除旧数据——搬家逻辑见 TaskRepo.SwitchStorage。
func SetDataLocation(dir string) error {
	path, err := storageLocationPath()
	if err != nil {
		return err
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清除存储位置配置失败: %w", err)
		}
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("存储位置路径无效: %w", err)
	}
	def, err := DefaultDataDir()
	if err != nil {
		return err
	}
	if samePath(abs, def) {
		// 指回默认目录等价于没有配置：移掉指针，避免默认目录里的旧指针
		// 把后续启动带到别处。
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清除存储位置配置失败: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	data, err := json.MarshalIndent(storageLocation{DataDir: abs}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化存储位置配置失败: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("写入存储位置配置失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写入存储位置配置失败: %w", err)
	}
	return nil
}

// StorageInfo 是设置页展示的存储概况。
type StorageInfo struct {
	Dir        string `json:"dir"`         // 当前生效的数据根目录
	DefaultDir string `json:"default_dir"` // 默认位置（指针文件所在目录）
	DBPath     string `json:"db_path"`     // 当前数据库文件
	SkillsDir  string `json:"skills_dir"`  // AI 技能目录
	Custom     bool   `json:"custom"`      // 是否用户配置的位置
	DBSize     int64  `json:"db_size"`     // 数据库文件字节数
}

// DataRoot 推导数据库所在目录（与 images/files/docs 的推导同法：PRAGMA）。
func (r *TaskRepo) DataRoot() (string, error) {
	var file string
	rows, err := r.db.Query("PRAGMA database_list")
	if err != nil {
		return "", fmt.Errorf("推导数据目录失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, f string
		if err := rows.Scan(&seq, &name, &f); err == nil && name == "main" {
			file = f
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if file == "" {
		return "", fmt.Errorf("数据库未关联文件（内存库等），无法定位数据目录")
	}
	return physicalPath(filepath.Dir(file)), nil
}

// StorageInfo 读取当前存储概况（设置页回显）。
func (r *TaskRepo) StorageInfo() (*StorageInfo, error) {
	root, err := r.DataRoot()
	if err != nil {
		return nil, err
	}
	def, err := DefaultDataDir()
	if err != nil {
		return nil, err
	}
	info := &StorageInfo{
		Dir:        root,
		DefaultDir: def,
		DBPath:     filepath.Join(root, "todo.db"),
		SkillsDir:  filepath.Join(root, "skills"),
		Custom:     !samePath(root, def),
	}
	if fi, err := os.Stat(info.DBPath); err == nil {
		info.DBSize = fi.Size()
	}
	return info, nil
}

// StorageDirState 是「选择目录」后的探测结果，供前端决定复制还是直接采用。
type StorageDirState struct {
	Path        string `json:"path"`
	Exists      bool   `json:"exists"`
	Empty       bool   `json:"empty"`
	HasDatabase bool   `json:"has_database"` // 目录里已有 todo.db
	HasData     bool   `json:"has_data"`     // 已有 images/files/docs/skills 之一
}

// InspectStorageDir 探测候选目录（不存在 = 可直接使用，按空目录处理）。
func InspectStorageDir(dir string) (*StorageDirState, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("请选择目标目录")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("路径无效: %w", err)
	}
	st := &StorageDirState{Path: abs, Empty: true}
	entries, err := os.ReadDir(abs)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取目标目录失败: %w", err)
	}
	st.Exists = true
	st.Empty = len(entries) == 0
	for _, e := range entries {
		switch e.Name() {
		case "todo.db":
			st.HasDatabase = true
		case "images", "files", "docs", "skills":
			st.HasData = true
		}
	}
	return st, nil
}

// SnapshotTo 导出当前库的一致性快照到 dst（VACUUM INTO：包含 WAL 中未
// checkpoint 的数据，且不阻塞正常读写）。dst 必须不存在。
func (r *TaskRepo) SnapshotTo(dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理目标数据库失败: %w", err)
	}
	quoted := "'" + strings.ReplaceAll(filepath.ToSlash(dst), "'", "''") + "'"
	if _, err := r.db.Exec("VACUUM INTO " + quoted); err != nil {
		return fmt.Errorf("导出数据库快照失败: %w", err)
	}
	return nil
}

// SwitchStorage 切换数据存放位置并返回新位置概况（重启后生效）。
//
// useExisting=false：目标必须是空目录，复制当前数据（快照 + 旁路目录）；
// useExisting=true：目标已有 todo.db，直接采用该目录的数据（导入/恢复场景）。
// 指针最后写入；失败时尽力清理本次复制产生的文件，不动原位置数据。
func (r *TaskRepo) SwitchStorage(dir string, useExisting bool) (*StorageInfo, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("请选择目标目录")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("路径无效: %w", err)
	}
	root, err := r.DataRoot()
	if err != nil {
		return nil, err
	}
	if samePath(abs, root) {
		return nil, errors.New("目标目录已经是当前存储位置")
	}
	if pathWithin(abs, root) || pathWithin(root, abs) {
		return nil, errors.New("目标目录不能是当前数据目录的子目录或父目录")
	}

	targetExisted := false
	if _, err := os.Stat(abs); err == nil {
		targetExisted = true
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("创建目标目录失败: %w", err)
	}
	destDB := filepath.Join(abs, "todo.db")
	var copied []string

	if useExisting {
		if _, err := os.Stat(destDB); err != nil {
			return nil, fmt.Errorf("目标目录里没有 todo.db，无法直接采用")
		}
	} else {
		entries, err := os.ReadDir(abs)
		if err != nil {
			return nil, fmt.Errorf("读取目标目录失败: %w", err)
		}
		if len(entries) > 0 {
			return nil, errors.New("目标目录非空：请选一个空目录复制数据，或选择已有 todo.db 的目录直接使用")
		}
		if err := r.SnapshotTo(destDB); err != nil {
			return nil, err
		}
		copied, err = copySideData(root, abs)
		if err != nil {
			cleanupSwitch(abs, targetExisted, copied)
			return nil, err
		}
	}

	if err := SetDataLocation(abs); err != nil {
		if !useExisting {
			cleanupSwitch(abs, targetExisted, copied)
		}
		return nil, err
	}

	info := &StorageInfo{
		Dir:       abs,
		DBPath:    destDB,
		SkillsDir: filepath.Join(abs, "skills"),
	}
	if def, err := DefaultDataDir(); err == nil {
		info.DefaultDir = def
		info.Custom = !samePath(abs, def)
	}
	if fi, err := os.Stat(destDB); err == nil {
		info.DBSize = fi.Size()
	}
	return info, nil
}

// copySideData 复制数据根目录下除数据库本体外的全部条目（images/files/docs/
// skills 以及未来新增的旁路目录），返回已复制的顶层名字，供失败回滚。
func copySideData(srcRoot, dstRoot string) ([]string, error) {
	entries, err := os.ReadDir(srcRoot)
	if err != nil {
		return nil, fmt.Errorf("读取当前数据目录失败: %w", err)
	}
	var copied []string
	for _, e := range entries {
		name := e.Name()
		if isDBFile(name) || name == storageLocationFileName || strings.HasSuffix(name, ".tmp") {
			continue
		}
		if err := copyTree(filepath.Join(srcRoot, name), filepath.Join(dstRoot, name)); err != nil {
			return copied, fmt.Errorf("复制 %s 失败: %w", name, err)
		}
		copied = append(copied, name)
	}
	return copied, nil
}

// cleanupSwitch 回滚一次失败的切换：只删本次复制产生的条目。
func cleanupSwitch(target string, targetExisted bool, copied []string) {
	if !targetExisted {
		_ = os.RemoveAll(target)
		return
	}
	_ = os.Remove(filepath.Join(target, "todo.db"))
	for _, name := range copied {
		_ = os.RemoveAll(filepath.Join(target, name))
	}
}

// isDBFile 判断是否是 SQLite 主库或其 WAL/journal 旁路文件。
func isDBFile(name string) bool {
	return name == "todo.db" || strings.HasPrefix(name, "todo.db-")
}

// copyTree 递归复制文件或目录（不保留符号链接语义，按普通文件读取）。
func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyFile(src, dst, info.Mode().Perm())
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// pathWithin 判断 child 是否位于 parent 之内（不含相等）。
func pathWithin(child, parent string) bool {
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	if err != nil {
		return false
	}
	if rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// samePath 比较两个路径是否指向同一位置（Windows 大小写不敏感）。
func samePath(a, b string) bool {
	pa := filepath.Clean(physicalPath(a))
	pb := filepath.Clean(physicalPath(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(pa, pb)
	}
	return pa == pb
}
