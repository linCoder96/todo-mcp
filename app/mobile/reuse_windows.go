//go:build windows

package mobile

import "syscall"

// Windows 保持默认绑定行为（实测 TIME_WAIT 下重启复用稳定，CI 与本机
// 均无回退问题）；且 SO_REUSEADDR 在 Windows 语义激进（允许抢占活跃监听），
// SO_REUSEPORT 类双绑定风险更大，不启用。签名与 reuse_unix.go 对齐。
func reuseAddr(network, addr string, conn syscall.RawConn) error {
	return nil
}
