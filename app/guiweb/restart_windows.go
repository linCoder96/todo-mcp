//go:build windows

package guiweb

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// createNoWindow CREATE_NO_WINDOW：重启协程不闪控制台窗口。
const createNoWindow = 0x08000000

// restartProcess 延迟拉起当前 exe 并退出旧进程。
//
// 与更新安装同一套路：cmd 里先 ping 约 2 秒（等旧进程释放单实例锁），
// 再 start 新进程；新进程仍走正常单实例启动，数据位置指针已在切换时写好。
func restartProcess(quit func()) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位当前程序: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	cmdLine := `ping -n 3 127.0.0.1 >nul & start "" ` + quoteCmdArg(exe)
	// CmdLine 直传、绕开 Go 的 EscapeArg（会把内嵌引号转成 \"，cmd 不认；
	// 与 app/ai/command_windows.go 同一坑、同一解法）。cmd 名照传，
	// /c 之后才是真正的命令行。
	cmd := exec.Command("cmd")
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
		CmdLine:       "/c " + cmdLine,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动重启命令失败: %w", err)
	}
	go func() {
		time.Sleep(700 * time.Millisecond)
		if quit != nil {
			quit()
		}
	}()
	return nil
}

// quoteCmdArg 给 cmd 的 start 参数加双引号（Windows 路径不含双引号，
// start 的第一个空引号是窗口标题占位）。
func quoteCmdArg(s string) string {
	return `"` + s + `"`
}
