//go:build windows

package guiweb

import (
	"syscall"
	"unsafe"
)

var (
	clipUser32   = syscall.NewLazyDLL("user32.dll")
	clipKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procOpenClipboard    = clipUser32.NewProc("OpenClipboard")
	procCloseClipboard   = clipUser32.NewProc("CloseClipboard")
	procGetClipboardData = clipUser32.NewProc("GetClipboardData")
	procGlobalLock       = clipKernel32.NewProc("GlobalLock")
	procGlobalUnlock     = clipKernel32.NewProc("GlobalUnlock")
	procSleep            = clipKernel32.NewProc("Sleep")
)

// cfUnicodeText 是 CF_UNICODETEXT 剪贴板格式号。
const cfUnicodeText = 13

// clipboardText 用 Win32 读 CF_UNICODETEXT。失败各步返回空串，不 panic。
// 粘贴瞬间 WebView2 可能仍占用剪贴板，OpenClipboard 会失败——重试若干次。
func clipboardText() string {
	opened := false
	for i := 0; i < 20; i++ {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			opened = true
			break
		}
		procSleep.Call(10)
	}
	if !opened {
		return ""
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(h)
	// UTF16ToString 读到首个 NUL 结束；1<<20 上限仅作安全切片长度。
	return syscall.UTF16ToString((*[1 << 20]uint16)(unsafe.Pointer(p))[:])
}
