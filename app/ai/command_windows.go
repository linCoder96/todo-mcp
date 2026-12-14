//go:build windows

// Windows 命令执行实现。关键点（都是实测坑）：
//   - CREATE_NO_WINDOW + HideWindow：GUI 是 windowsgui 构建、自身无控制台，
//     子进程 cmd 不带此标志会每次弹一个黑色控制台窗口；
//   - SysProcAttr.CmdLine 直传命令行：Go 的 EscapeArg 把内嵌引号转成 \"，
//     cmd 不认，带引号路径的命令会被转坏；
//   - 输出编码（cmd 对管道恒为 GBK）在 command.go 的 decodeOutput 统一归一；
//   - 超时/取消杀整棵进程树：TerminateProcess 只杀 cmd 自己，孙进程
//     （如 cmd /c ping 里的 ping）攥着输出管道让 Wait 挂到其自然退出
//     （实测 1s 超时拖成 2s）——Cancel 换 taskkill /T /F 杀全树，
//     taskkill 自身也藏窗口（GUI 无控制台）；WaitDelay 兜底防泄漏。
package ai

import (
	"context"
	"io"
	"os/exec"
	"strconv"
	"syscall"
)

const createNoWindow = 0x08000000

func buildCommand(ctx context.Context, command string, stdout, stderr io.Writer) (*exec.Cmd, error) {
	// CmdLine 直传命令行、绕开 Go 的参数引号转义：EscapeArg 会把内嵌引号
	// 转成 \"，而 cmd 不认 \"——实测 type "带引号路径" 被转坏后找不到文件。
	// 原样交给 cmd 自己解析，带空格路径/引号的命令才能正常执行。
	cmd := exec.CommandContext(ctx, "cmd")
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
		CmdLine:       "/c " + command,
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killer := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		killer.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		return killer.Run()
	}
	cmd.WaitDelay = commandWaitDelay
	return cmd, nil
}
