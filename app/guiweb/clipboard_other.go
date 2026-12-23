//go:build !windows

package guiweb

// clipboardText 非 Windows 平台无 Win32 剪贴板 API，返回空串（不参与兜底）。
func clipboardText() string { return "" }
