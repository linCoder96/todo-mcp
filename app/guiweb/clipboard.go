// clipboard.go 暴露 OS 剪贴板纯文本读取给前端。
// 背景（2026-12-23）：WebView2 在剪贴板含图片/文件时，paste 事件的
// clipboardData 只暴露 Files，getData("text/plain"/"text/html") 一律为空——
// 但 Windows 剪贴板本身仍持有 CF_UNICODETEXT。IM「复制带图消息」因此丢文字。
// 前端在「有附件但文本为空」时调用本绑定，用 Win32 直接读回文本兜底。
// 实际读取按平台分文件：clipboard_windows.go / clipboard_other.go。
package guiweb

// ClipboardText 返回当前 OS 剪贴板的纯文本（无则空串）。非 Windows 平台
// 由 clipboard_other.go 返回空串。
func (s *TaskService) ClipboardText() string {
	return clipboardText()
}
