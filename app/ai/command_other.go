//go:build !windows

// 非 Windows 命令执行实现：sh -c，输出天然 UTF-8，无窗口概念。
// 超时/取消必须杀整棵进程树：CommandContext 默认只 kill sh 一个进程，
// 孙进程（如 sh -c "sleep 3" 里的 sleep）会攥住输出管道不放，Wait 一直
// 挂到它自然退出（CI ubuntu 实测 1s 超时拖成 3s）。Setpgid 把子进程立成
// 独立进程组，Cancel 用负 pid 杀整组；WaitDelay 兜底防管道泄漏。
package ai

import (
	"context"
	"io"
	"os/exec"
	"syscall"
)

func buildCommand(ctx context.Context, command string, stdout, stderr io.Writer) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // 负 pid = 整个进程组
	}
	cmd.WaitDelay = commandWaitDelay
	return cmd, nil
}
