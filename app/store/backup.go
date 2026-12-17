// 本地备份（2026-12-17，backup_config 单行表，v19 迁移）：把主库一致性快照
// 到数据目录（VACUUM INTO），按份数滚动清理。纯 GUI 侧能力，MCP 模式不感知。
//
// 设计口径（.docs/2026-12-17-backup/requirements.md）：
//   - 产物 todo-YYYYMMDD-HHMMSS.db 与主库同目录同权限，不另设备份目录；
//     命名避开 todo.db-*（SQLite WAL/journal 旁路文件前缀），防止清理误伤。
//   - enabled = 每日巡检开关；keep = 滚动保留份数（钳制 1~30）。与 app_prefs
//     分表原因同 ai_config（app_prefs 由前端 SavePrefs 全量覆盖，两个写入方
//     共用一行会互相覆盖）。
//   - 只清理本程序产物（todo-*.db 白名单），绝对不动 todo.db 本体。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// backupKeepMin/Max 是 keep 的钳制边界；BackupKeepDefault 是默认保留份数。
const (
	backupKeepMin     = 1
	backupKeepMax     = 30
	BackupKeepDefault = 7
)

// BackupConfig 是备份设置。零值配合 Clamp 即默认行为（开启、保留 7 份）。
type BackupConfig struct {
	Enabled   bool  // 每日自动备份巡检开关（启动时检查，≥24h 才补一次）
	Keep      int   // 滚动保留份数，钳制 1~30
	UpdatedAt int64 // 由 store 写入（UnixMilli），调用方无需设置
}

// Clamp 把 Keep 钳制到合法区间（nil 安全），返回自身便于链式使用。
func (c *BackupConfig) Clamp() *BackupConfig {
	if c == nil {
		return nil
	}
	if c.Keep < backupKeepMin {
		c.Keep = backupKeepMin
	}
	if c.Keep > backupKeepMax {
		c.Keep = backupKeepMax
	}
	return c
}

const backupConfigID = 1 // 单行表固定主键

// LoadBackupConfig 读取备份设置；无行返回默认值（开启、保留 7 份）——备份
// 是默认开启的兜底能力，从未配置过也应按默认行为巡检。库错误原样上抛。
func (r *TaskRepo) LoadBackupConfig() (*BackupConfig, error) {
	var c BackupConfig
	var enabled int
	err := r.db.QueryRow(
		`SELECT enabled, keep, updated_at FROM backup_config WHERE id = ?`, backupConfigID,
	).Scan(&enabled, &c.Keep, &c.UpdatedAt)
	if err == nil {
		c.Enabled = enabled != 0
		return c.Clamp(), nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return &BackupConfig{Enabled: true, Keep: BackupKeepDefault}, nil
	}
	return nil, fmt.Errorf("读取备份配置失败: %w", err)
}

// SaveBackupConfig 全量覆盖写入备份设置（UPSERT，可重复调用）。Keep 越界
// 时钳制（设置页 UI 也限 1~30，双保险），不报错。
func (r *TaskRepo) SaveBackupConfig(c *BackupConfig) error {
	if c == nil {
		return fmt.Errorf("备份配置不能为空")
	}
	c.Clamp()
	c.UpdatedAt = time.Now().UnixMilli()
	enabled := 0
	if c.Enabled {
		enabled = 1
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO backup_config (id, enabled, keep, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   enabled = excluded.enabled, keep = excluded.keep, updated_at = excluded.updated_at`,
		backupConfigID, enabled, c.Keep, c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("保存备份配置失败: %w", err)
	}
	return nil
}

// backupFileRe 匹配本程序产生的备份文件名 todo-YYYYMMDD-HHMMSS.db（含同秒
// 冲突的 -N 序列变体 todo-YYYYMMDD-HHMMSS-2.db）。主库 todo.db 与 WAL/journal
// 旁路（todo.db-*）都不匹配，白名单天然不伤本体。
var backupFileRe = regexp.MustCompile(`^todo-\d{8}-\d{6}(?:-(\d+))?\.db$`)

// backupDirName 是数据根目录下的备份子目录（产物统一收在 backups/ 里，
// 不与主库本体混放）。
const backupDirName = "backups"

// backupsDir 返回备份子目录路径（不负责创建）。
func backupsDir(root string) string {
	return filepath.Join(root, backupDirName)
}

// backupTimeLayout 是备份文件名中的时间部分格式。
const backupTimeLayout = "20060102-150405"

// backupFileName 生成备份文件名。同秒已存在时追加 -2/-3 序列后缀。
func backupFileName(dir string, at time.Time) (string, error) {
	base := "todo-" + at.Format(backupTimeLayout) + ".db"
	if _, err := os.Stat(filepath.Join(dir, base)); errors.Is(err, os.ErrNotExist) {
		return base, nil
	}
	for n := 2; ; n++ {
		name := fmt.Sprintf("todo-%s-%d.db", at.Format(backupTimeLayout), n)
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
	}
}

// BackupNow 立即做一次备份：VACUUM INTO 一致性快照到数据目录 backups/
// 子目录 todo-YYYYMMDD-HHMMSS.db，然后按 keep 滚动清理旧备份。返回备份文件名。
func (r *TaskRepo) BackupNow() (string, error) {
	root, err := r.DataRoot()
	if err != nil {
		return "", err
	}
	dir := backupsDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建备份目录失败: %w", err)
	}
	name, err := backupFileName(dir, time.Now())
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, name)
	if err := r.SnapshotTo(dst); err != nil {
		return "", err
	}
	cfg, err := r.LoadBackupConfig()
	if err != nil {
		return name, err // 备份已成功；清理失败不掩盖成功，错误交调用方记日志
	}
	if err := pruneBackups(dir, cfg.Keep); err != nil {
		return name, err
	}
	return name, nil
}

// BackupInfo 是一条备份的元数据（设置页列表回显）。
type BackupInfo struct {
	Name string `json:"name"` // 文件名 todo-YYYYMMDD-HHMMSS.db
	Size int64  `json:"size"` // 字节数
	At   int64  `json:"at"`   // 备份时间（UnixMilli，取自文件名）
}

// ListBackups 列出备份子目录 backups/ 里的备份（白名单 todo-*.db），按时间
// 倒序（最新在前）。目录不存在或无备份返回空切片，不报错。
func (r *TaskRepo) ListBackups() ([]BackupInfo, error) {
	root, err := r.DataRoot()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(backupsDir(root))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []BackupInfo{}, nil
		}
		return nil, fmt.Errorf("读取备份目录失败: %w", err)
	}
	var list []BackupInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := backupFileRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		info := BackupInfo{Name: e.Name()}
		if fi, err := e.Info(); err == nil {
			info.Size = fi.Size()
		}
		// 序列后缀（-2/-3）与基础名同一次备份，时间取基础名部分即可。
		if t, err := time.ParseInLocation(backupTimeLayout, e.Name()[len("todo-"):len("todo-")+len(backupTimeLayout)], time.Local); err == nil {
			info.At = t.UnixMilli()
		}
		list = append(list, info)
	}
	// 同名（同秒不同序列）时间相同，再按名字倒序保证确定性。
	for i := 1; i < len(list); i++ {
		for j := i; j > 0; j-- {
			a, b := list[j], list[j-1]
			if a.At > b.At || (a.At == b.At && a.Name > b.Name) {
				list[j], list[j-1] = list[j-1], list[j]
			} else {
				break
			}
		}
	}
	if list == nil {
		list = []BackupInfo{}
	}
	return list, nil
}

// DeleteBackup 删除指定备份文件。只接受白名单内的备份文件名（拒绝路径
// 分隔符、todo.db 本体等），防目录穿越。文件不存在视为已删除（幂等）。
func (r *TaskRepo) DeleteBackup(name string) error {
	if !backupFileRe.MatchString(name) {
		return fmt.Errorf("非法备份文件名: %q", name)
	}
	root, err := r.DataRoot()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(backupsDir(root), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除备份失败: %w", err)
	}
	return nil
}

// LatestBackupTime 返回最近一次备份的时间（UnixMilli）；从未备份过返回
// 0。每日巡检用它判断距上次备份是否 ≥24h。目录读不出按从未备份处理
// （下次巡检会补一次），不掩盖真正的库错误。
func (r *TaskRepo) LatestBackupTime() (int64, error) {
	list, err := r.ListBackups()
	if err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	return list[0].At, nil // 列表倒序，[0] 即最新
}

// pruneBackups 按 keep 滚动清理旧备份（列表倒序，keep 之后的全删）。
// 只删白名单文件，删除失败收集为聚合错误（尽量多删）。
func pruneBackups(root string, keep int) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("读取数据目录失败: %w", err)
	}
	type item struct {
		name string
		at   int64
	}
	var list []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := backupFileRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		at := int64(0)
		if t, err := time.ParseInLocation(backupTimeLayout, e.Name()[len("todo-"):len("todo-")+len(backupTimeLayout)], time.Local); err == nil {
			at = t.UnixMilli()
		}
		list = append(list, item{e.Name(), at})
	}
	// 倒序（新在前），keep 之后的是旧备份。
	for i := 1; i < len(list); i++ {
		for j := i; j > 0; j-- {
			a, b := list[j], list[j-1]
			if a.at > b.at || (a.at == b.at && a.name > b.name) {
				list[j], list[j-1] = list[j-1], list[j]
			} else {
				break
			}
		}
	}
	var errs []string
	start := clampKeep(keep)
	if start >= len(list) {
		return nil // 备份数未超 keep，无可清理
	}
	for _, it := range list[start:] {
		if err := os.Remove(filepath.Join(root, it.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Sprintf("%s: %v", it.name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("清理旧备份失败: %s", strings.Join(errs, "; "))
	}
	return nil
}

// clampKeep 把 keep 钳到 1~backupKeepMax。
func clampKeep(keep int) int {
	if keep < backupKeepMin {
		return backupKeepMin
	}
	if keep > backupKeepMax {
		return backupKeepMax
	}
	return keep
}
