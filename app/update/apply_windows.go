//go:build windows

package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// createNoWindow CREATE_NO_WINDOW：重启协程不闪控制台窗口。
const createNoWindow = 0x08000000

// isHTTPSURL 更新包地址只接受 https 绝对地址。自替换 exe 是不可逆动作，
// 明文 http 可被中间人换成任意程序，故主源与备源同一红线（security.md §5）。
func isHTTPSURL(u string) bool {
	return strings.HasPrefix(u, "https://")
}

// Apply 下载 zip 并自替换当前 exe，最后以延迟命令拉起新进程。
//
// 流程：下载 zip 到临时目录 → 解出 exe 到 <exe>.new（与当前 exe 同卷，
// rename 跨卷会失败）→ 当前 exe 改名 <exe>.old（Windows 允许重命名运行中的
// exe）→ 新 exe 移入原路径 → 延迟约 2 秒重启（等旧进程退出释放单实例锁，
// 否则新进程会被当作二次启动直接退出）。失败时尽力回滚，不动用户数据。
func Apply(ctx context.Context, client *http.Client, st *Status, exePath string, execFn Executor, onProgress func(received, total int64)) error {
	if st == nil || st.DownloadURL == "" {
		return errors.New("没有可用的更新包")
	}
	if !isHTTPSURL(st.DownloadURL) {
		return errors.New("更新包地址无效")
	}
	zipPath := filepath.Join(os.TempDir(), fmt.Sprintf("todo-mcp-update-%d.zip", time.Now().UnixNano()))
	defer os.Remove(zipPath)
	if err := Download(ctx, client, st.DownloadURL, zipPath, onProgress); err != nil {
		// 主源失败（断流/404）：换成备源再试一次（CNB ↔ GitHub 互为备胎）。
		if !isHTTPSURL(st.DownloadFallback) {
			return err
		}
		if onProgress != nil {
			onProgress(0, st.AssetSize) // 进度归零，前端进度条重来
		}
		if fbErr := Download(ctx, client, st.DownloadFallback, zipPath, onProgress); fbErr != nil {
			return fmt.Errorf("%w（备源 %s 同样失败: %v）", err, st.DownloadFallback, fbErr)
		}
	}

	// 新 exe 先落到同目录（同卷 rename 才可靠）。
	newExe := exePath + ".new"
	if err := ExtractExeFromZip(zipPath, exeName, newExe); err != nil {
		return err
	}

	oldPath := exePath + ".old"
	// 上次遗留的 .old 尽力删掉（可能被杀软短暂锁定，删不掉就换名占用）。
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		os.Remove(newExe)
		return fmt.Errorf("替换失败（无法重命名当前程序）: %w", err)
	}
	if err := os.Rename(newExe, exePath); err != nil {
		_ = os.Rename(oldPath, exePath) // 回滚，保住可用的旧 exe
		return fmt.Errorf("替换失败（无法写入新程序）: %w", err)
	}

	if execFn == nil {
		execFn = defaultExecutor
	}
	// ping -n 3 约 2 秒（timeout 在无控制台/输入重定向下不可靠）；
	// start 后旧进程退出，新进程以正常单实例启动。文件名固定无空格，无需内层引号。
	cmdLine := `ping -n 3 127.0.0.1 >nul & start todo-mcp.exe`
	if err := execFn("cmd", []string{"/c", cmdLine}, filepath.Dir(exePath)); err != nil {
		// 替换已完成，仅自动拉起失败：提示用户手动启动即可，不回滚。
		return fmt.Errorf("更新已就位，但自动重启失败: %w", err)
	}
	return nil
}

// CleanupOld 删除更新后遗留的 <exe>.old（新进程启动时调用，失败静默：
// 杀软可能仍在扫描旧文件，留到下次启动再清）。
func CleanupOld(exePath string) {
	_ = os.Remove(exePath + ".old")
}

// defaultExecutor 隐藏窗口、脱离父进程启动延迟重启命令。
func defaultExecutor(name string, args []string, dir string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Start()
}
