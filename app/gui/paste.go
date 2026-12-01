// 粘贴附件（2026-11-30，任务「任务应支持复制图片和文件进去」）：把剪贴板里的图片/
// 文件贴进任务。三处入口共用一套读取（readClipboard）：
//   - 快捷新建：暂存为输入框上方的 chips，回车建任务时一并挂上（staging）；
//   - 编辑弹窗：附件区立即入库（「粘贴附件」按钮 / 快捷键 / 拖放）；
//   - 任务列表：键盘焦点在行上时按粘贴键直接贴进该行任务，toast 可「查看」。
//
// Viva v0.6.7 的限制（Windows 与 Linux 同）：聚焦的文本框先吃掉普通 Ctrl+V，应用
// 看不到；而 ui.TextField 对「剪贴板里没有文本」的粘贴（纯截图）没有回调——所以
// 在输入框里按 Ctrl+V 贴截图是静默无效的。应对：
//   - Ctrl+Shift+V（Primary+Shift+V）不归文本框，任何位置都能到达应用；
//   - 输入框旁常驻「粘贴附件」按钮（文案随剪贴板内容变：粘贴图片 / 粘贴 N 个文件）；
//   - 在输入框里贴「资源管理器复制的文件」时，文本框贴进来的是文件名——按文件名识别
//     （captureFilePaste），回退文本并把文件挂上。
package gui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// ---- 剪贴板读取 ----

// clipKind 是剪贴板里可粘贴内容的类别（缓存；见 refreshClipboardState）。
type clipKind uint8

const (
	clipNone  clipKind = iota // 没有图片、文件或路径
	clipImage                 // 位图：截图、浏览器「复制图片」
	clipFiles                 // 资源管理器复制的文件，或文本里的文件路径
)

// clipContent 是一次读到的剪贴板内容：位图（PNG 字节）或一组文件路径。
type clipContent struct {
	png   []byte
	paths []string
}

func (c clipContent) empty() bool { return len(c.png) == 0 && len(c.paths) == 0 }

const (
	noClipText   = "剪贴板里没有图片、文件或路径"
	pasteTooltip = "粘贴剪贴板里的图片、文件或文件路径：图片存为图片附件，文件存为引用。输入框里贴截图请点这里或按 Ctrl+Shift+V"
)

// readClipboard 读剪贴板：先看位图，再看文件对象，最后解析文本里的路径。顺序
// 不能反——资源管理器复制文件时剪贴板里同时有文件名文本。
func (m *model) readClipboard() (clipContent, error) {
	var content clipContent
	png, err := app.ClipboardImagePNG()
	if err == nil && len(png) > 0 {
		content.png = png
		return content, nil
	}
	if err != nil && !errors.Is(err, app.ErrNoImage) {
		return content, err // 有图片但转不出 PNG（过大等）：如实报错，不往下找文件
	}
	paths, _ := app.ClipboardFiles()
	if len(paths) == 0 {
		paths = clipboardTextPaths()
	}
	content.paths = paths
	return content, nil
}

// clipForPaste 读剪贴板并处理空内容/错误（errorText 提示）；返回空内容表示没贴。
func (m *model) clipForPaste() clipContent {
	content, err := m.readClipboard()
	switch {
	case err != nil:
		m.errorText = "读取剪贴板失败：" + err.Error()
	case content.empty():
		m.errorText = noClipText
	default:
		m.errorText = ""
	}
	m.refreshClipboardState()
	return content
}

// refreshClipboardState 刷新剪贴板类别缓存与「粘贴附件」按钮文案。绘制与逐键输入
// 都只读缓存、不碰剪贴板，所以读取只发生在：窗口激活、剪贴板变化通知（gui.go）、
// 每次粘贴之后。
func (m *model) refreshClipboardState() {
	m.clipKind, m.clipCount, m.pasteLabel = clipNone, 0, "粘贴附件"
	if app.HasClipboardImage() {
		m.clipKind, m.clipCount, m.pasteLabel = clipImage, 1, "粘贴图片"
		return
	}
	paths, _ := app.ClipboardFiles()
	if len(paths) == 0 {
		paths = clipboardTextPaths()
	}
	if len(paths) > 0 {
		m.clipKind, m.clipCount = clipFiles, len(paths)
		if len(paths) == 1 {
			m.pasteLabel = "粘贴文件"
		} else {
			m.pasteLabel = "粘贴 " + strconv.Itoa(len(paths)) + " 个文件"
		}
	}
}

// ---- 粘贴目标 ----

// pasteByContext 把剪贴板贴进「当前任务」：抽屉开着贴抽屉的，编辑弹窗开着贴正在
// 编辑的；任务清单页键盘焦点在行上就贴那一行，否则进快捷新建的暂存。返回 false =
// 这里没有可贴的目标（日历/仪表盘页），按键交还给页面。
func (m *model) pasteByContext() bool {
	switch {
	case m.detailOpen:
		m.pasteIntoTask(m.detailKey.task)
	case m.editModalOpen && m.editingID != "":
		m.pasteIntoTask(m.editingID)
	case m.section == navSections[0]:
		if m.list.HasFocus() {
			if task := m.pasteRowTask(); task != nil {
				m.pasteIntoTask(task.ID)
				return true
			}
		}
		m.pasteIntoComposer()
	default:
		return false
	}
	return true
}

// pasteRowTask 键盘焦点所在行的任务（组头行不算）。
func (m *model) pasteRowTask() *store.Task {
	index := m.list.Selected()
	if index < 0 || index >= len(m.tasks) {
		return nil
	}
	return m.tasks[index].Task
}

// pasteIntoTask 把剪贴板贴进已有任务：位图 → 图片附件；文件/路径 → 引用附件。
// 贴进抽屉或编辑弹窗里的任务时结果就在眼前（缩略图 / chips），不弹 toast——toast
// 在右下角，会压住弹窗的保存/取消；只有行内粘贴这类结果不在视线里的才弹（「查看」
// 打开抽屉）。
func (m *model) pasteIntoTask(taskID string) {
	content := m.clipForPaste()
	if content.empty() {
		return
	}
	title := ""
	if len(content.png) > 0 {
		if _, err := m.repo.AddImageBytes(taskID, pastedImageName(), content.png); err != nil {
			m.errorText = err.Error()
			return
		}
		m.afterAttachmentChange(nil)
		title = "已粘贴 1 张图片"
	} else if added := m.attachRefPaths(taskID, content.paths); added > 0 {
		title = "已粘贴 " + strconv.Itoa(added) + " 个文件"
	}
	if title != "" && !m.attachmentsOnScreen(taskID) {
		m.toastPasted(taskID, title)
	}
}

// attachmentsOnScreen 这个任务的附件此刻是否正显示在抽屉或编辑弹窗里。
func (m *model) attachmentsOnScreen(taskID string) bool {
	return m.detailOpen && m.detailKey.task == taskID || m.editModalOpen && m.editingID == taskID
}

// pasteIntoComposer 把剪贴板内容暂存到快捷新建（图片随新任务存为图片附件，文件/
// 路径存为引用），chips 画在输入框上方，回车时一并挂上。
func (m *model) pasteIntoComposer() {
	content := m.clipForPaste()
	if content.empty() {
		return
	}
	if len(content.png) > 0 {
		m.stage(stagedItem{kind: stagedPNG, png: content.png, name: pastedImageName()})
		return
	}
	m.stagePaths(content.paths)
}

// toastPasted 往已有任务里粘贴的反馈：toast 带「查看」，点开抽屉看大图。
func (m *model) toastPasted(taskID, title string) {
	description := ""
	if task := m.taskOf(taskID); task != nil {
		description = "「" + task.Title + "」"
	}
	m.pasteToastTask = taskID
	m.pasteToastID = m.toaster.ShowAction(title, description, ui.ToastSuccess, "查看")
}

// 粘贴位图的文件名「剪贴板图片 2026-12-01 08.54.56.png」：带年份和时间，入库后同一任务里
// 多次粘贴也分得开。chip 上放不下这么长的名字（会被截成看不出区别的「剪贴板图片
// 2026-12-0…」），所以 chip 只显示「剪贴板图片」、把时间放到副文案（pastedImageChip）。
const (
	pastedImagePrefix = "剪贴板图片"
	pastedTimeLayout  = "2006-01-02 15.04.05"
	pastedImageSuffix = ".png"
)

// pastedImageName 剪贴板位图入库的文件名。
func pastedImageName() string {
	return pastedImagePrefix + " " + time.Now().Format(pastedTimeLayout) + pastedImageSuffix
}

// pastedImageChip 报告 fileName 是不是粘贴进来的位图；是则给出 chip 上显示的名字与
// 时间副文案（去掉年份：「12-01 08:54:56」）。
func pastedImageChip(fileName string) (name, sub string, ok bool) {
	stamp, found := strings.CutPrefix(fileName, pastedImagePrefix+" ")
	if !found {
		return "", "", false
	}
	stamp = strings.TrimSuffix(stamp, pastedImageSuffix)
	if parsed, err := time.Parse(pastedTimeLayout, stamp); err != nil || parsed.Format(pastedTimeLayout) != stamp {
		return "", "", false
	}
	return pastedImagePrefix, stamp[len("2006-"):], true
}

// ---- 输入框里粘贴「文件名」的识别 ----

// captureFilePaste 识别「往文本框里粘贴了资源管理器复制的文件」：这种粘贴落到
// 文本框的是文件名文本。全部满足才算：剪贴板缓存说有文件（clipKind，不读剪贴板）、
// 新值比旧值多出不止一个字符（逐键输入不读剪贴板）、多出来的正好是剪贴板文本。
// 命中则把文本回退成旧值、把文件交给 attach；调用方要 RequestFrame，回退才会在
// 下一帧落到编辑器上。
func (m *model) captureFilePaste(value *string, seen string, attach func(paths []string)) bool {
	if m.clipKind != clipFiles || len(*value) < len(seen)+2 {
		return false
	}
	text, err := app.ClipboardText()
	if err != nil || text == "" {
		return false
	}
	rest, ok := withoutInsertion(*value, seen, text)
	if !ok {
		return false
	}
	paths, err := app.ClipboardFiles()
	if err != nil || len(paths) == 0 {
		paths = clipboardTextPaths()
	}
	if len(paths) == 0 {
		return false
	}
	*value = rest
	attach(paths)
	return true
}

// withoutInsertion 报告 newer 是否等于 seen 把某一段（可以是空段）换成 inserted 的
// 结果——光标处插入，或粘贴替换掉选区——是则返回 seen（回退值）。逐个候选位置试：
// 只取最长公共前缀会漏掉「粘贴的文本以输入框已有内容开头」的情形（abc 前贴 abcd）。
func withoutInsertion(newer, seen, inserted string) (string, bool) {
	if len(inserted) > len(newer) {
		return "", false
	}
	// newer = seen[:at] + inserted + seen[q:]（q ≥ at）：余下的部分是 seen[at:] 的后缀
	for at := 0; ; at++ {
		if strings.HasPrefix(newer[at:], inserted) && strings.HasSuffix(seen[at:], newer[at+len(inserted):]) {
			return seen, true
		}
		if at >= len(seen) || at >= len(newer) || seen[at] != newer[at] {
			return "", false
		}
	}
}

// ---- 快捷新建的暂存 ----

// stagedKind 暂存项的来源，决定建任务后怎么入库（与抽屉同一套语义：拖入的图片
// 文件拷为图片附件，拖入的其它文件拷贝入库，粘贴的文件只存引用）。
type stagedKind uint8

const (
	stagedPNG       stagedKind = iota + 1 // 剪贴板位图 → AddImageBytes
	stagedImageFile                       // 拖入的图片文件 → AddImageFile
	stagedFileCopy                        // 拖入的其它文件 → AddFileCopy
	stagedFileRef                         // 粘贴的文件 / 路径 → AddFileRef
)

// stagedItem 一个暂存的附件。展示文案在建项时算好，绘制不重复拼接。
type stagedItem struct {
	id          int
	kind        stagedKind
	png         []byte
	path        string
	name        string // 完整文件名
	short       string // chip 上显示的名字（粘贴的位图只显示「剪贴板图片」）
	sub         string // 副文案：粘贴时间 / 大小 /「引用 · 大小」
	badge       string // 文件扩展名徽标（图片项为空，画缩略图）
	removeLabel string // 「移除附件」按钮的可达名
}

// stageSource 是暂存项的不可变快照，作为缩略图 Effect 的键：暂存一变就换一个新
// 快照，Effect 视为新键重载；run 只读快照，不碰 model。
type stageSource struct{ items []stagedItem }

// newStageLoad 快捷新建暂存项的缩略图加载：位图从字节解码，图片文件按路径读。
func newStageLoad() *ui.EffectState[[]thumb, *stageSource] {
	return ui.NewEffectKeyed(func(ctx context.Context, source *stageSource) ([]thumb, error) {
		thumbs := make([]thumb, len(source.items))
		for i, item := range source.items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if item.badge != "" {
				continue
			}
			var (
				bitmap gfx.Bitmap
				width  float32
				height float32
				err    error
			)
			if item.kind == stagedPNG {
				bitmap, width, height, err = decodeThumbnailBytes(item.png)
			} else {
				bitmap, width, height, err = decodeThumbnail(item.path)
			}
			if err != nil {
				continue // 单张损坏跳过，chip 退成占位块
			}
			thumbs[i] = thumb{image: store.TaskImage{FileName: item.name}, bitmap: bitmap, width: width, height: height}
		}
		return thumbs, nil
	})
}

// stage 加一个暂存项并换新快照（缩略图 Effect 随之重载）。
func (m *model) stage(item stagedItem) {
	m.stageSeq++
	item.id = m.stageSeq
	if item.kind != stagedPNG && item.kind != stagedImageFile {
		item.badge = extBadge(item.name)
	}
	item.short = item.name
	if item.kind == stagedPNG {
		if short, sub, ok := pastedImageChip(item.name); ok {
			item.short, item.sub = short, sub
		}
	}
	item.removeLabel = "移除附件 " + item.name
	m.setStaging(append(m.staging, item))
	m.errorText = ""
}

// setStaging 换暂存列表：快照与缩略图一并重建。
func (m *model) setStaging(items []stagedItem) {
	m.staging = items
	m.stageSource, m.stageThumbs = nil, nil
	if len(items) > 0 {
		m.stageSource = &stageSource{items: items}
	}
}

// stagePaths 把粘贴/复制的文件路径暂存为引用附件（与抽屉「从剪贴板引用」同语义）。
func (m *model) stagePaths(paths []string) {
	for _, path := range paths {
		item := stagedItem{kind: stagedFileRef, path: path, name: filepath.Base(path), sub: "引用"}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			item.sub = "引用 · " + fileSizeLabel(info.Size())
		}
		m.stage(item)
	}
}

// stageDropped 拖进快捷新建的文件：图片文件随任务存为图片附件，其它文件拷贝入库
// （与抽屉拖放区同语义）。
func (m *model) stageDropped(paths []string) {
	for _, path := range paths {
		kind := stagedFileCopy
		if isImagePath(path) {
			kind = stagedImageFile
		}
		m.stage(stagedItem{kind: kind, path: path, name: filepath.Base(path), sub: fileSizeLabel(fileSize(path))})
	}
}

// removeStaged 移除一个暂存项。
func (m *model) removeStaged(id int) {
	kept := make([]stagedItem, 0, len(m.staging))
	for _, item := range m.staging {
		if item.id != id {
			kept = append(kept, item)
		}
	}
	m.setStaging(kept)
}

// attachStaged 建完任务后把暂存项逐个入库；单个失败不中断其余，返回首个错误。
func (m *model) attachStaged(taskID string, items []stagedItem) error {
	var fail error
	for _, item := range items {
		var err error
		switch item.kind {
		case stagedPNG:
			_, err = m.repo.AddImageBytes(taskID, item.name, item.png)
		case stagedImageFile:
			_, err = m.repo.AddImageFile(taskID, item.path)
		case stagedFileCopy:
			_, err = m.repo.AddFileCopy(taskID, item.path)
		case stagedFileRef:
			_, err = m.repo.AddFileRef(taskID, item.path)
		}
		if err != nil && fail == nil {
			fail = err
		}
	}
	return fail
}

// stagedTitle 没填标题却有暂存附件时，用第一个附件的文件名（去扩展名）当标题。
func stagedTitle(items []stagedItem) string {
	if len(items) == 0 {
		return ""
	}
	return strings.TrimSuffix(items[0].name, filepath.Ext(items[0].name))
}

// isImagePath 按扩展名判断图片文件（内容是否真能解码由 store 入库时校验）。
func isImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// fileSize 文件大小；读不到为 0。
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

// extBadge chip 上的扩展名徽标：大写、至多 4 个字符；没有扩展名记 FILE。
func extBadge(name string) string {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), "."))
	if ext == "" {
		return "FILE"
	}
	if len(ext) > 4 {
		ext = ext[:4]
	}
	return ext
}

// ---- chip ----

// chip 的尺寸（逻辑像素）：左侧缩略图/徽标位，名称列定宽让 chip 等宽排列。
// 一个 chip 宽 206：编辑弹窗主体 432 宽放得下两个一行，快捷新建一栏三个一行。
const (
	chipThumbW    float32 = 52
	chipThumbH    float32 = 36
	chipTextWidth float32 = 104
	chipRemove    float32 = 22 // 「×」的命中区：14 号字的行高 21，18 会装不下
)

// chip 一个附件 chip：缩略图或扩展名徽标 + 名称/副文案 + 可选的「×」移除。
// c 须已带键（c.Key / c.KeyInt）：chip 里有可点控件，行要按附件身份命名。
// badge 非空画徽标，否则画缩略图（th 为 nil 或还没解码出来时画占位块）。
func (m *model) chip(c ui.C, name, sub, badge, removeLabel string, th *thumb, onRemove func()) {
	theme := m.pageTheme
	ui.Row(c).Shrink(0).Height(chipThumbH + 12).Pad(6).Gap(8).Items(ui.Center).
		Background(theme.Muted).Radius(theme.Metrics.RadiusItem()).Clip().Children(func() {
		if badge != "" {
			ui.Row(c).Shrink(0).Size(chipThumbW, chipThumbH).Center().
				Background(theme.Primary.WithAlpha(0.12)).Radius(theme.Metrics.RadiusItem()).
				Children(func() {
					ui.Text(c, badge).FontSize(11).Weight(gfx.WeightSemibold).Color(theme.Primary)
				})
		} else {
			ui.Row(c).Shrink(0).Size(chipThumbW, chipThumbH).Center().
				Background(theme.MutedForeground.WithAlpha(0.12)).Radius(theme.Metrics.RadiusItem()).Clip().
				Children(func() {
					if th == nil || len(th.bitmap.Pix) == 0 {
						return
					}
					width, height := fitSize(th.width, th.height, chipThumbW, chipThumbH)
					ui.Image(c, th.bitmap).Width(width).Height(height)
				})
		}
		ui.Column(c).Width(chipTextWidth).Gap(2).Children(func() {
			ui.Text(c, name).Ellipsis().FontSize(theme.Metrics.FontSizeS)
			ui.Text(c, sub).Ellipsis().FontSize(theme.Metrics.FontSizeS).Muted()
		})
		if removeLabel != "" {
			remove := ui.Row(c).Shrink(0).Size(chipRemove, chipRemove).Center().Radius(chipRemove/2).
				Hit(ui.ID(c), removeLabel).
				Hover(ui.Look{}.Background(theme.Hover)).
				Children(func() { ui.Text(c, "×").FontSize(14).Muted() })
			if remove.Clicked() {
				c.After(onRemove)
			}
		}
	})
}

// stagedChips 快捷新建输入框上方的暂存 chips。
func (m *model) stagedChips(c ui.C) {
	ui.Flow(c).Gap(8).Children(func() {
		for i := range m.staging {
			item := &m.staging[i]
			id := item.id
			var th *thumb
			if i < len(m.stageThumbs) && len(m.stageThumbs[i].bitmap.Pix) > 0 {
				th = &m.stageThumbs[i]
			}
			m.chip(c.KeyInt(id), item.short, item.sub, item.badge, item.removeLabel, th, func() { m.removeStaged(id) })
		}
	})
}

// fitSize 把 w×h 等比缩进 maxW×maxH（小图不放大）。
func fitSize(w, h, maxW, maxH float32) (float32, float32) {
	if w <= 0 || h <= 0 {
		return maxW, maxH
	}
	if scale := min(maxW/w, maxH/h); scale < 1 {
		return w * scale, h * scale
	}
	return w, h
}
