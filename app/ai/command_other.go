//go:build !windows

// 非 Windows 命令执行实现：sh -c，输出天然 UTF-8，无窗口概念。
package ai

import (
	"context"
	"io"
	"os/exec"
)

func buildCommand(ctx context.Context, command string, stdout, stderr io.Writer) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd, nil
}
