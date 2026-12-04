// 文件附件（2026-11-26）：与图片附件（images.go）同源的详情抽屉扩展。
// 抽屉从「图片附件」改为「附件」，上半部是缩略图网格，下半部是文件列表：
//   - copy 模式：文件已拷贝进应用数据目录，可「打开文件」；
//   - ref 模式：只存源路径引用，可「复制引用地址」（拷贝到剪贴板）。
//
// 添加方式与图片一致：文件对话框（所有文件）、拖放、剪贴板粘贴的文件。
// 删除用 remove_file（copy 连文件删，ref 只删记录）。
package gui

import (
	"fmt"
	"os"
	"strings"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// syncDetailFiles 在 refresh 尾部同步抽屉当前任务的文件列表（与 syncDetail 同源：
// 任务被删则清空；任务仍在则取最新文件列表，供抽屉直接绘制，不经异步 Effect——
// 文件没有解码成本，列表是纯元数据，取一次即可）。
func (m *model) syncDetailFiles() {
	if !m.detailOpen {
		return
	}
	files, err := m.repo.ListFiles(m.detailKey.task)
	if err != nil {
		m.errorText = err.Error()
		return
	}
	m.detailFiles = nil
	for _, file := range files {
		m.detailFiles = append(m.detailFiles, *file)
	}
}

// pickFilesTo 打开系统文件对话框选任意文件（可多选），拷入应用数据目录。
//
// 对话框经 c.After 推迟到本次绘制结束后打开：Viva 要求原生对话框不得在绘制
// 进行中打开（gfx.Canvas.AfterPaint 的约定），在点击的事件过程里同步打开时，
// 对话框自己的嵌套消息循环会把本窗口的事件重入到尚未结束的这次绘制里，选择
// 完文件回到页面后弹窗收不了尾（任务 01a2406c：任务编辑导入文件后文件选择
// 弹窗关不掉）。只能在控件的点击处理里调用。
func (m *model) pickFilesTo(c ui.C, taskID string) {
	c.After(func() {
		paths, err := app.OpenFiles(app.OpenFileOptions{
			Title:         "添加文件",
			AllowMultiple: true,
		})
		if err != nil {
			m.errorText = fmt.Sprintf("打开文件对话框失败：%v", err)
			return
		}
		m.attachCopyFilesTo(taskID, paths)
	})
}

// attachCopyFilesTo 把磁盘文件逐份拷贝到指定任务（upload 模式）。
func (m *model) attachCopyFilesTo(taskID string, paths []string) {
	var fail error
	for _, path := range paths {
		if _, err := m.repo.AddFileCopy(taskID, path); err != nil && fail == nil {
			fail = err
		}
	}
	if fail != nil {
		m.errorText = fmt.Sprintf("添加文件失败：%v", fail)
	}
	m.afterAttachmentChange(fail)
}

// attachRefFromClipboard 把剪贴板内容存为路径引用（抽屉「从剪贴板引用」按钮）：
// 先取文件对象（资源管理器里复制的文件）；没有则解析剪贴板文本里的路径
// （每行一个，支持引号包裹与 file:// 前缀——从任何地方复制路径都能贴）。
func (m *model) attachRefFromClipboard() {
	paths, err := app.ClipboardFiles()
	if err != nil || len(paths) == 0 {
		paths = clipboardTextPaths()
	}
	if len(paths) == 0 {
		m.errorText = noClipText
		return
	}
	if added := m.attachRefPaths(m.detailKey.task, paths); added > 0 {
		m.toaster.Show(fmt.Sprintf("已引用 %d 个文件", added), "", ui.ToastSuccess)
	}
}

// attachRefPaths 逐个把路径存为指定任务的引用附件；单个失败（不存在、是目录）不中断
// 其余路径，首个错误进错误条。返回成功个数，toast 由调用方按入口给。
func (m *model) attachRefPaths(taskID string, paths []string) int {
	var fail error
	added := 0
	for _, path := range paths {
		if _, err := m.repo.AddFileRef(taskID, path); err != nil {
			if fail == nil {
				fail = err
			}
			continue
		}
		added++
	}
	if fail != nil {
		m.errorText = fmt.Sprintf("添加文件引用失败（%d 成功）：%v", added, fail)
	}
	m.afterAttachmentChange(fail)
	return added
}

// maxClipPathText 剪贴板文本超过这个长度就不再逐行当路径试（粘贴按钮文案会在每次
// 剪贴板变化时解析它；复制的长文不是路径清单）。
const maxClipPathText = 8 << 10

// clipboardTextPaths 解析剪贴板文本里的文件路径：每行一个；只保留磁盘上
// 真实存在的路径（引用不存在的路径没有意义，AddFileRef 也会拒绝）。
func clipboardTextPaths() []string {
	text, err := app.ClipboardText()
	if err != nil || strings.TrimSpace(text) == "" || len(text) > maxClipPathText {
		return nil
	}
	paths := make([]string, 0, 4)
	for _, line := range strings.Split(text, "\n") {
		if path := cleanRefPath(line); path != "" && fileExists(path) {
			paths = append(paths, path)
		}
	}
	return paths
}

// cleanRefPath 清理一行路径文本：去空白、file:// 前缀（file:///C:/x 归一为
// C:/x）与成对引号包裹（浏览器「复制文件地址」常带）。
func cleanRefPath(line string) string {
	path := strings.TrimSpace(line)
	path = strings.TrimPrefix(path, "file://")
	// 去协议后形如 /C:/x 的，去掉多余的首个斜杠（Unix 路径不受影响）
	if len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	if len(path) >= 2 {
		if (path[0] == '"' && path[len(path)-1] == '"') || (path[0] == '\'' && path[len(path)-1] == '\'') {
			path = path[1 : len(path)-1]
		}
	}
	return strings.TrimSpace(path)
}

// removeFile 删除任务的一个文件附件（抽屉与编辑弹窗共用；copy 连文件删，ref 只删记录）。
func (m *model) removeFile(taskID, fileID string) {
	if err := m.repo.RemoveFile(taskID, fileID); err != nil {
		m.errorText = err.Error()
		return
	}
	m.afterAttachmentChange(nil)
}

// openDetailFile 打开 copy 模式文件的系统默认程序（OpenPath 拒绝可执行文件，
// 反馈给用户）。ref 模式提示用「复制引用地址」。
func (m *model) openDetailFile(file store.TaskFile) {
	if file.Kind != store.FileCopy {
		m.toaster.Show("这是引用地址，不是本地副本", "用「复制引用地址」取路径", ui.ToastInfo)
		return
	}
	path, err := m.repo.FilePath(file.TaskID, file.StoredName)
	if err != nil {
		m.errorText = err.Error()
		return
	}
	if err := app.OpenPath(path); err != nil {
		m.errorText = fmt.Sprintf("打开文件失败：%v", err)
	}
}

// copyFilePath 把文件的可用绝对路径复制到剪贴板：copy 模式 = 应用数据目录里的
// 副本；ref 模式 = 源路径。返回给 toast 显示。
func (m *model) copyFilePath(file store.TaskFile) string {
	path := file.SrcPath
	if file.Kind == store.FileCopy {
		var err error
		path, err = m.repo.FilePath(file.TaskID, file.StoredName)
		if err != nil {
			m.errorText = err.Error()
			return ""
		}
	}
	if err := app.SetClipboardText(path); err != nil {
		m.errorText = fmt.Sprintf("复制失败：%v", err)
		return ""
	}
	return path
}

// fileExists 判断文件是否存在（ref 引用有效性检查）。
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// fileAccessible 判断文件是否可用：copy 目录文件存在，或 ref 源路径存在。
func (m *model) fileAccessible(file store.TaskFile) bool {
	path := file.SrcPath
	if file.Kind == store.FileCopy {
		var err error
		path, err = m.repo.FilePath(file.TaskID, file.StoredName)
		if err != nil {
			return false
		}
	}
	return fileExists(path)
}

// fileSizeLabel 文件大小展示文案。
func fileSizeLabel(size int64) string {
	switch {
	case size >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

// fileDisplay 文件行主文案：ref 模式加「（引用）」后缀；copy 模式即文件名。
func fileDisplay(file store.TaskFile) string {
	if file.Kind == store.FileRef {
		return file.FileName + "（引用）"
	}
	return file.FileName
}

// filesPanel 抽屉内的文件区：每个文件一张两行卡片——
//
//	首行：引用徽标 + 文件名（Grow+Ellipsis，不再被按钮挤没）+ 大小；
//	次行：操作按钮（Flow 自动换行，抽屉 400 宽装不下三个长按钮也不会裁切）。
func (m *model) filesPanel(c ui.C) {
	theme := m.pageTheme
	if len(m.detailFiles) == 0 {
		ui.Text(c, "还没有文件").FontSize(theme.Metrics.FontSizeS).Muted()
		return
	}
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for i := range m.detailFiles {
			file := m.detailFiles[i] // 按值捕获：c.After 闭包不依赖切片存续
			ui.Column(c.Key(file.ID)).FillWidth().Gap(4).Children(func() {
				ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
					if file.Kind == store.FileRef {
						// 引用标记徽标：Badge 文本即可达名
						ui.Badge(c, "引用").Secondary()
					}
					name := ui.Text(c, fileDisplay(file)).Grow(1).Ellipsis().FontSize(theme.Metrics.FontSizeS)
					if !m.fileAccessible(file) {
						name.Muted()
					}
					ui.Text(c, fileSizeLabel(file.Size)).Shrink(0).FontSize(theme.Metrics.FontSizeS).Muted()
				})
				ui.Flow(c).Gap(6).Children(func() {
					if ui.Button(c, "打开文件:"+file.FileName).XSmall().Ghost().Clicked() {
						c.After(func() { m.openDetailFile(file) })
					}
					if ui.Button(c, "复制引用地址:"+file.FileName).XSmall().Ghost().Clicked() {
						c.After(func() {
							if path := m.copyFilePath(file); path != "" {
								m.toaster.Show("已复制引用地址", path, ui.ToastSuccess)
							}
						})
					}
					if ui.Button(c, "删除文件:"+file.FileName).XSmall().Ghost().Destructive().Clicked() {
						c.After(func() { m.removeFile(m.detailKey.task, file.ID) })
					}
				})
			})
		}
	})
}
