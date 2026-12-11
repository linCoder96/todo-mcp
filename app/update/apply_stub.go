//go:build !windows

package update

import (
	"context"
	"errors"
	"net/http"
)

// ErrUnsupported 非 Windows 平台不支持应用内安装（macOS/Linux 引导到 Release 页）。
var ErrUnsupported = errors.New("当前平台不支持应用内安装，请到 Release 页手动下载")

// Apply 非 Windows 平台桩：检查更新可用，安装走下载页。
func Apply(context.Context, *http.Client, *Status, string, Executor, func(received, total int64)) error {
	return ErrUnsupported
}

// CleanupOld 非 Windows 无自替换残留，空操作。
func CleanupOld(string) {}
