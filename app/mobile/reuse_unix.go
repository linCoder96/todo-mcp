//go:build !windows

package mobile

import (
	"syscall"
)

// golang.org/zh-cn：非 Windows 平台 SO_REUSEADDR 允许绑定处于 TIME_WAIT 的
// 地址（重启复用同端口的关键）；Windows 由 reuseAddr_windows.go 走另一路径。
func reuseAddr(network, addr string, conn syscall.RawConn) error {
	var opErr error
	err := conn.Control(func(fd uintptr) {
		opErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return opErr
}
