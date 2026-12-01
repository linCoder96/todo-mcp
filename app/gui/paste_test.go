// 粘贴附件的 GUI 测试（2026-11-30，任务「任务应支持复制图片和文件进去」）：快捷新建的
// 暂存 chips、行聚焦时的 Ctrl+V、编辑弹窗里的粘贴与拖放、输入框里「文件名粘贴」的识别。
// 剪贴板内容都写进 Driver 的私有剪贴板，不碰真实剪贴板。
package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"todo-mcp/app/store"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// setClipImage 把截图放进 Driver 的剪贴板并刷新模型缓存（真实应用里由剪贴板变化通知
// 刷新并请求重绘），重画一帧让按钮文案跟上。
func setClipImage(t *testing.T, driver *app.Driver, m *model, png []byte) {
	t.Helper()
	if err := driver.SetClipboardImage(png); err != nil {
		t.Fatal(err)
	}
	m.refreshClipboardState()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
}

// setClipFiles 模拟「资源管理器里复制了文件」：剪贴板里既有文件也有它们的文件名文本。
func setClipFiles(t *testing.T, driver *app.Driver, m *model, paths ...string) {
	t.Helper()
	driver.SetClipboardFiles(paths)
	m.refreshClipboardState()
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
}

// pasteChord 按一次粘贴键，返回这次按键是否被接管（文本框或应用）。
func pasteChord(t *testing.T, driver *app.Driver, modifiers gfx.Modifiers) bool {
	t.Helper()
	handled, err := driver.ShortcutChord(modifiers, 'v')
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	return handled
}

// clickRowBody 点任务行的行身（列表自己的命中，不是行里的复选框或标题），让列表拿到键盘焦点。
func clickRowBody(t *testing.T, driver *app.Driver, title string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == title && hit.Role == gfx.RoleOption {
			if err := driver.Click(hit.Bounds.X+hit.Bounds.Width*0.75, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("找不到任务行 %q 的行身（role=option）：%v", title, hitLabels(driver))
}

// showsHit 可点控件里有没有这个名字。Hit 盒子的可达名只进 Hits 不进 Labels——chip 上的
// 「×」移除就是这种控件。
func showsHit(driver *app.Driver, want string) bool {
	for _, label := range hitLabels(driver) {
		if strings.Contains(label, want) {
			return true
		}
	}
	return false
}

// waitUntil 泵帧直到条件成立（缩略图 Effect 是异步的）。
func waitUntil(t *testing.T, driver *app.Driver, done func() bool, what string) {
	t.Helper()
	for range 300 {
		if done() {
			return
		}
		if err := driver.Paint(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

// thumbsLoaded 缩略图列表非空且都已解码出位图。
func thumbsLoaded(thumbs []thumb) bool {
	if len(thumbs) == 0 {
		return false
	}
	for i := range thumbs {
		if len(thumbs[i].bitmap.Pix) == 0 {
			return false
		}
	}
	return true
}

// assertTextsInWindow 所有画出来的文字都落在窗口内。与 assertLayoutClean 的差别是
// 不查「空白标签」：缩略图在快照里是一条没有文字的标签（抽屉的测试同样因此不跑
// assertLayoutClean）。
func assertTextsInWindow(t *testing.T, driver *app.Driver) {
	t.Helper()
	frame := driver.Frame()
	for _, label := range driver.Snapshot().Labels {
		if strings.TrimSpace(label.Value) == "" {
			continue
		}
		b := label.Bounds
		if label.Clipped {
			b = label.Clip
		}
		if b.X < -1 || b.Y < -1 || b.X+b.Width > frame.Width+1 || b.Y+b.Height > frame.Height+1 {
			t.Fatalf("layout: 文本 %q 越界: %+v, frame=%+v", label.Value, b, frame)
		}
	}
}

// TestComposerPasteImage：剪贴板里有截图 → 按钮文案变「粘贴图片」；点了出现带缩略图的
// chip；不填标题直接回车也建任务（标题取图片名），图片随任务入库，暂存清空。
func TestComposerPasteImage(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)

	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	if m.pasteLabel != "粘贴图片" || m.clipKind != clipImage {
		t.Fatalf("剪贴板有图片时按钮应提示「粘贴图片」：%q kind=%v", m.pasteLabel, m.clipKind)
	}
	click(t, driver, "粘贴图片")
	if len(m.staging) != 1 || m.staging[0].kind != stagedPNG {
		t.Fatalf("点「粘贴图片」应暂存 1 个位图：%+v（错误 %q）", m.staging, m.errorText)
	}
	waitUntil(t, driver, func() bool { return thumbsLoaded(m.stageThumbs) }, "暂存缩略图解码")
	if !showsHit(driver, "移除附件 ") {
		t.Fatalf("输入框上方应出现 chip：%v", hitLabels(driver))
	}
	assertTextsInWindow(t, driver)

	// 不填标题回车：建任务并挂图
	click(t, driver, "快捷新建")
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("回车应新建 1 条任务：%d err=%v（错误 %q）", len(tasks), err, m.errorText)
	}
	if count, _ := repo.ImageCount(tasks[0].ID); count != 1 {
		t.Fatalf("图片应随任务入库：%d（错误 %q）", count, m.errorText)
	}
	if !strings.HasPrefix(tasks[0].Title, pastedImagePrefix+" ") {
		t.Fatalf("没填标题时应用图片名当标题：%q", tasks[0].Title)
	}
	if len(m.staging) != 0 || m.quickAdd != "" {
		t.Fatalf("建完任务应清空暂存与输入框：staging=%d quickAdd=%q", len(m.staging), m.quickAdd)
	}
	if !shows(driver, "图 1") {
		t.Fatalf("行内应出现图片徽标：%v", labelValues(driver))
	}
}

// TestComposerPasteFilesAndRemoveChip：复制的文件贴成引用 chip（可移除），填标题回车 →
// 任务带引用附件。
func TestComposerPasteFilesAndRemoveChip(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)

	dir := t.TempDir()
	keep := filepath.Join(dir, "保留.xlsx")
	drop := filepath.Join(dir, "移除.txt")
	for _, path := range []string{keep, drop} {
		if err := os.WriteFile(path, []byte("内容"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setClipFiles(t, driver, m, keep, drop)
	if m.pasteLabel != "粘贴 2 个文件" {
		t.Fatalf("按钮文案应带文件数：%q", m.pasteLabel)
	}
	click(t, driver, "粘贴 2 个文件")
	if len(m.staging) != 2 || m.staging[0].kind != stagedFileRef || m.staging[0].sub == "" {
		t.Fatalf("应暂存 2 个引用：%+v（错误 %q）", m.staging, m.errorText)
	}
	if !showsHit(driver, "移除附件 移除.txt") {
		t.Fatalf("应出现文件 chip：%v", hitLabels(driver))
	}
	click(t, driver, "移除附件 移除.txt")
	if len(m.staging) != 1 || m.staging[0].path != keep {
		t.Fatalf("移除 chip 后应只剩 1 个暂存：%+v", m.staging)
	}

	typeInto(t, driver, "快捷新建", "带文件的新任务")
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 || tasks[0].Title != "带文件的新任务" {
		t.Fatalf("回车应按输入的标题建任务：%+v err=%v（错误 %q）", tasks, err, m.errorText)
	}
	files, _ := repo.ListFiles(tasks[0].ID)
	if len(files) != 1 || files[0].Kind != store.FileRef || files[0].SrcPath != keep {
		t.Fatalf("粘贴的文件应存为引用：%+v（错误 %q）", files, m.errorText)
	}
}

// TestComposerPasteNothing：剪贴板没有可贴的内容时提示，不产生 chip。
func TestComposerPasteNothing(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)
	m.refreshClipboardState()
	click(t, driver, "粘贴附件")
	if m.errorText != noClipText || len(m.staging) != 0 {
		t.Fatalf("空剪贴板应提示且不暂存：error=%q staging=%d", m.errorText, len(m.staging))
	}
	if total, _ := repo.Count(store.TaskFilter{}); total != 0 {
		t.Fatal("不应产生任务")
	}
}

// TestQuickAddCapturesFileNamePaste：输入框聚焦时 Ctrl+V 贴「复制的文件」，文本框收到的
// 是文件名——识别后文本回退、文件挂成 chip。普通 Ctrl+V 贴截图则被文本框吃掉（Viva
// v0.6.7 的限制，见 paste.go 包注释），这里固定下来，框架哪天放行了能第一时间知道；
// Ctrl+Shift+V 不归文本框，到得了应用。
func TestQuickAddCapturesFileNamePaste(t *testing.T) {
	m, _ := newTestModel(t)
	driver := open(t, m)
	typeInto(t, driver, "快捷新建", "写给")

	report := filepath.Join(t.TempDir(), "报告.xlsx")
	if err := os.WriteFile(report, []byte("内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	setClipFiles(t, driver, m, report)
	pasteChord(t, driver, gfx.ModifierControl)
	if m.quickAdd != "写给" || len(m.staging) != 1 || m.staging[0].path != report {
		t.Fatalf("文件名粘贴应回退文本并挂成 chip：quickAdd=%q staging=%+v", m.quickAdd, m.staging)
	}
	if !shows(driver, "写给") || shows(driver, "写给报告") {
		t.Fatalf("输入框应只显示原文：%v", labelValues(driver))
	}

	// 纯截图：文本框吃掉普通 Ctrl+V，应用看不到，什么都不发生
	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	pasteChord(t, driver, gfx.ModifierControl)
	if len(m.staging) != 1 {
		t.Fatalf("输入框里的普通 Ctrl+V 贴截图应被文本框吃掉（框架限制）：staging=%d", len(m.staging))
	}
	if !pasteChord(t, driver, gfx.ModifierControl|gfx.ModifierShift) {
		t.Fatal("Ctrl+Shift+V 应到达应用")
	}
	if len(m.staging) != 2 || m.staging[1].kind != stagedPNG || m.quickAdd != "写给" {
		t.Fatalf("Ctrl+Shift+V 应把截图暂存：%+v quickAdd=%q", m.staging, m.quickAdd)
	}
}

// TestRowFocusedPaste：点一行让列表拿到键盘焦点，Ctrl+V 贴进那一行任务（不是别的任务，
// 也不进暂存）；toast 的「查看」打开该任务的抽屉。
func TestRowFocusedPaste(t *testing.T) {
	m, repo := newTestModel(t)
	target, err := repo.Create(store.TaskInput{Title: "要贴图的任务"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.Create(store.TaskInput{Title: "无关任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	clickRowBody(t, driver, "要贴图的任务")
	if !m.list.HasFocus() || m.pasteRowTask() == nil || m.pasteRowTask().ID != target.ID {
		t.Fatalf("点行身应让列表获得焦点并选中该行：hasFocus=%v selected=%d", m.list.HasFocus(), m.list.Selected())
	}
	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	if !pasteChord(t, driver, gfx.ModifierControl) {
		t.Fatal("列表聚焦时 Ctrl+V 应到达应用")
	}
	if count, _ := repo.ImageCount(target.ID); count != 1 {
		t.Fatalf("应贴进焦点行任务：%d（错误 %q）", count, m.errorText)
	}
	if count, _ := repo.ImageCount(other.ID); count != 0 || len(m.staging) != 0 {
		t.Fatalf("不应贴进别的任务或暂存：other=%d staging=%d", count, len(m.staging))
	}
	if !shows(driver, "已粘贴 1 张图片") || !shows(driver, "「要贴图的任务」") {
		t.Fatalf("应有粘贴反馈 toast：%v", labelValues(driver))
	}
	if err := driver.Advance(600 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	clickLast(t, driver, "查看")
	if !m.detailOpen || m.detailKey.task != target.ID {
		t.Fatalf("toast 的「查看」应打开该任务的抽屉：open=%v task=%s", m.detailOpen, m.detailKey.task)
	}
}

// TestCtrlShiftVInQuickAddGoesToComposer：输入框聚焦时 Ctrl+Shift+V 贴进快捷新建的暂存，
// 而不是之前点过的那一行。
func TestCtrlShiftVInQuickAddGoesToComposer(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "之前点过的任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)

	clickRowBody(t, driver, "之前点过的任务")
	click(t, driver, "快捷新建")
	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	if !pasteChord(t, driver, gfx.ModifierControl|gfx.ModifierShift) {
		t.Fatal("Ctrl+Shift+V 应到达应用")
	}
	if len(m.staging) != 1 {
		t.Fatalf("应进暂存：%d（错误 %q）", len(m.staging), m.errorText)
	}
	if count, _ := repo.ImageCount(task.ID); count != 0 {
		t.Fatalf("输入框聚焦时不应贴进行任务：%d", count)
	}
}

// TestPasteIgnoredOnOtherSections：日历 / 仪表盘页没有可贴的目标，按键不被接管。
func TestPasteIgnoredOnOtherSections(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "不该被贴的任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	for _, section := range []string{navSections[1], navSections[2]} {
		m.section = section
		if pasteChord(t, driver, gfx.ModifierControl) {
			t.Fatalf("%s 页不应接管粘贴键", section)
		}
		if pasteChord(t, driver, gfx.ModifierControl|gfx.ModifierShift) {
			t.Fatalf("%s 页不应接管 Ctrl+Shift+V", section)
		}
	}
	if count, _ := repo.ImageCount(task.ID); count != 0 || len(m.staging) != 0 {
		t.Fatalf("别的页签上粘贴不应产生附件：image=%d staging=%d", count, len(m.staging))
	}
}

// TestModalPasteImageAndRemove：编辑弹窗底部「粘贴附件」立即入库；chip 带缩略图、可移除。
func TestModalPasteImageAndRemove(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "弹窗贴图任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:弹窗贴图任务")

	png, _ := guiTestPNG(t, t.TempDir(), "贴的图.png")
	setClipImage(t, driver, m, png)
	clickLast(t, driver, "粘贴附件")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if count, _ := repo.ImageCount(task.ID); count != 1 {
		t.Fatalf("弹窗里粘贴应立即入库：%d（错误 %q）", count, m.errorText)
	}
	waitUntil(t, driver, func() bool { return thumbsLoaded(m.editThumbs) }, "弹窗缩略图解码")
	if !showsHit(driver, "移除图片 ") {
		t.Fatalf("弹窗应显示图片 chip：%v", hitLabels(driver))
	}
	click(t, driver, "移除图片 ")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if count, _ := repo.ImageCount(task.ID); count != 0 {
		t.Fatalf("移除 chip 应删除图片：%d（错误 %q）", count, m.errorText)
	}
	waitUntil(t, driver, func() bool { return len(m.editThumbs) == 0 }, "移除后缩略图清空")
	if showsHit(driver, "移除图片 ") {
		t.Fatalf("移除后 chip 应消失：%v", hitLabels(driver))
	}
}

// TestModalPasteFilesShowRefChips：弹窗里粘贴复制的文件 → 引用附件 + 文件 chip。
func TestModalPasteFilesShowRefChips(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "弹窗贴文件任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:弹窗贴文件任务")

	report := filepath.Join(t.TempDir(), "报告.xlsx")
	if err := os.WriteFile(report, []byte("内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	setClipFiles(t, driver, m, report)
	clickLast(t, driver, "粘贴附件")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	files, _ := repo.ListFiles(task.ID)
	if len(files) != 1 || files[0].Kind != store.FileRef {
		t.Fatalf("应存为引用附件：%+v（错误 %q）", files, m.errorText)
	}
	if !showsHit(driver, "移除文件 报告.xlsx") {
		t.Fatalf("弹窗应显示文件 chip：%v", hitLabels(driver))
	}
	click(t, driver, "移除文件 报告.xlsx")
	if count, _ := repo.FileCount(task.ID); count != 0 {
		t.Fatalf("移除 chip 应删除文件引用：%d（错误 %q）", count, m.errorText)
	}
}

// TestModalCapturesFileNamePaste：标题输入框里贴「复制的文件」→ 标题不变，文件挂到任务。
func TestModalCapturesFileNamePaste(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "原标题"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:原标题")
	click(t, driver, "标题")

	report := filepath.Join(t.TempDir(), "报告.xlsx")
	if err := os.WriteFile(report, []byte("内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	setClipFiles(t, driver, m, report)
	pasteChord(t, driver, gfx.ModifierControl)
	if m.editTitle != "原标题" {
		t.Fatalf("文件名粘贴应回退标题：%q", m.editTitle)
	}
	files, _ := repo.ListFiles(task.ID)
	if len(files) != 1 || files[0].SrcPath != report {
		t.Fatalf("应把文件挂成引用附件：%+v（错误 %q）", files, m.errorText)
	}
}

// TestModalPasteWithShortcut：弹窗一打开焦点就在标题框里，普通 Ctrl+V 贴截图被文本框吃掉
// （框架限制）；Ctrl+Shift+V 贴进正在编辑的任务且不改动标题。焦点挪到文本框以外
// （Shift+Tab 回到弹窗的关闭按钮）后，普通 Ctrl+V 也贴进去。
func TestModalPasteWithShortcut(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "快捷键贴图任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:快捷键贴图任务")

	png, _ := guiTestPNG(t, t.TempDir(), "第一张.png")
	setClipImage(t, driver, m, png)
	pasteChord(t, driver, gfx.ModifierControl)
	if count, _ := repo.ImageCount(task.ID); count != 0 {
		t.Fatalf("标题框聚焦时普通 Ctrl+V 应被文本框吃掉（框架限制），却贴上了：%d", count)
	}
	if !pasteChord(t, driver, gfx.ModifierControl|gfx.ModifierShift) {
		t.Fatal("Ctrl+Shift+V 应到达应用")
	}
	if count, _ := repo.ImageCount(task.ID); count != 1 {
		t.Fatalf("Ctrl+Shift+V 应贴进正在编辑的任务：%d（错误 %q）", count, m.errorText)
	}
	if shows(driver, "已粘贴 1 张图片") {
		t.Fatalf("贴进弹窗里的任务时结果就在眼前，不应弹 toast 压住保存/取消：%v", labelValues(driver))
	}
	if m.editTitle != "快捷键贴图任务" {
		t.Fatalf("粘贴附件不应改动标题：%q", m.editTitle)
	}

	if err := driver.Key(gfx.KeyTab, gfx.ModifierShift); err != nil {
		t.Fatal(err)
	}
	png2, _ := guiTestPNG(t, t.TempDir(), "第二张.png")
	setClipImage(t, driver, m, png2)
	pasteChord(t, driver, gfx.ModifierControl)
	if count, _ := repo.ImageCount(task.ID); count != 2 {
		t.Fatalf("焦点不在文本框时普通 Ctrl+V 应贴进正在编辑的任务：%d（错误 %q）", count, m.errorText)
	}
}

// TestModalDropAttaches：把文件拖到弹窗主体上——图片文件挂成图片附件，其它文件拷贝入库。
func TestModalDropAttaches(t *testing.T) {
	m, repo := newTestModel(t)
	task, err := repo.Create(store.TaskInput{Title: "拖放弹窗任务"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	driver := open(t, m)
	click(t, driver, "编辑任务:拖放弹窗任务")
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	cx := m.attachBounds.X + m.attachBounds.Width/2
	cy := m.attachBounds.Y + m.attachBounds.Height/2
	_, pngPath := guiTestPNG(t, t.TempDir(), "拖的图.png")
	accepted, err := driver.Drop(gfx.FileDropEvent{
		Phase: gfx.FileDropDrop, X: cx, Y: cy, Paths: []string{pngPath, testFileForGUI(t, "拖的文档.txt", "文档")},
	})
	if err != nil || !accepted {
		t.Fatalf("拖到弹窗上应被认领：accepted=%v err=%v bounds=%+v", accepted, err, m.attachBounds)
	}
	if count, _ := repo.ImageCount(task.ID); count != 1 {
		t.Fatalf("图片文件应挂成图片附件：%d（错误 %q）", count, m.errorText)
	}
	if count, _ := repo.FileCount(task.ID); count != 1 {
		t.Fatalf("其它文件应拷贝为文件附件：%d（错误 %q）", count, m.errorText)
	}
}

// TestComposerDropStages：把文件拖到快捷新建这一块上（落在输入框上也算）→ 先暂存，
// 回车随任务一起入库。
func TestComposerDropStages(t *testing.T) {
	m, repo := newTestModel(t)
	driver := open(t, m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	if m.composeBounds.Width == 0 {
		t.Fatal("快捷新建块的矩形没有被记下")
	}
	cx := m.composeBounds.X + m.composeBounds.Width/2
	cy := m.composeBounds.Y + m.composeBounds.Height/2
	_, pngPath := guiTestPNG(t, t.TempDir(), "拖的图.png")
	txtPath := testFileForGUI(t, "拖的文档.txt", "文档")
	accepted, err := driver.Drop(gfx.FileDropEvent{
		Phase: gfx.FileDropDrop, X: cx, Y: cy, Paths: []string{pngPath, txtPath},
	})
	if err != nil || !accepted {
		t.Fatalf("拖到快捷新建上应被认领：accepted=%v err=%v bounds=%+v", accepted, err, m.composeBounds)
	}
	if len(m.staging) != 2 || m.staging[0].kind != stagedImageFile || m.staging[1].kind != stagedFileCopy {
		t.Fatalf("应暂存 2 项：%+v", m.staging)
	}
	if total, _ := repo.Count(store.TaskFilter{}); total != 0 {
		t.Fatal("拖入只暂存，回车前不应建任务")
	}

	typeInto(t, driver, "快捷新建", "拖放新建的任务")
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	tasks, err := repo.List(store.TaskFilter{}, 10, 0)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("回车应建 1 条任务：%d err=%v（错误 %q）", len(tasks), err, m.errorText)
	}
	if count, _ := repo.ImageCount(tasks[0].ID); count != 1 {
		t.Fatalf("拖入的图片文件应入库为图片：%d（错误 %q）", count, m.errorText)
	}
	if count, _ := repo.FileCount(tasks[0].ID); count != 1 {
		t.Fatalf("拖入的其它文件应入库为文件副本：%d（错误 %q）", count, m.errorText)
	}
	if len(m.staging) != 0 {
		t.Fatalf("建完任务应清空暂存：%d", len(m.staging))
	}
}

// TestDropOutsideTargetsNotClaimed：拖到没有目标的位置不认领（系统照常显示不可拖入）。
func TestDropOutsideTargetsNotClaimed(t *testing.T) {
	m, _ := newTestModel(t)
	driver := open(t, m)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	accepted, err := driver.Drop(gfx.FileDropEvent{
		Phase: gfx.FileDropDrop, X: 12, Y: float32(driver.Frame().Height - 12), Paths: []string{"C:/nowhere/x.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if accepted || len(m.staging) != 0 {
		t.Fatalf("无主位置不应认领：accepted=%v staging=%d", accepted, len(m.staging))
	}
}

// TestWithoutInsertion 「新值 = 旧值把某段换成剪贴板文本」的判定：光标在末尾、在开头、
// 在中间、替换选区都算；粘贴的文本以输入框已有内容开头也算；不相等的不算。
func TestWithoutInsertion(t *testing.T) {
	cases := []struct {
		newer, seen, inserted string
		want                  bool
	}{
		{"报告.xlsx", "", "报告.xlsx", true},
		{"写给报告.xlsx", "写给", "报告.xlsx", true},
		{"报告.xlsx写给", "写给", "报告.xlsx", true},
		{"前缀报告.xlsx后缀", "前缀后缀", "报告.xlsx", true},
		{"新文件.docx后缀", "旧文件.docx后缀", "新文件.docx", true}, // 替换选区
		{"abcdabc", "abc", "abcd", true},               // 粘贴的文本以已有内容开头
		{"写给别的字", "写给", "报告.xlsx", false},
		{"", "写过的内容", "报告.xlsx", false},
		{"报告.x", "", "报告.xlsx", false},
		{"写了两个字", "", "三个字的名字", false},
	}
	for _, tc := range cases {
		if _, ok := withoutInsertion(tc.newer, tc.seen, tc.inserted); ok != tc.want {
			t.Errorf("withoutInsertion(%q, %q, %q) = %v， want %v", tc.newer, tc.seen, tc.inserted, ok, tc.want)
		}
	}
}

// TestExtBadge 扩展名徽标：大写、至多 4 字符、无扩展名记 FILE。
func TestExtBadge(t *testing.T) {
	cases := map[string]string{
		"汕尾主配网账号202607.xlsx": "XLSX",
		"笔记.md":              "MD",
		"archive.tar.gz":     "GZ",
		"超长扩展名.toolong":      "TOOL",
		"README":             "FILE",
		".hidden":            "HIDD", // filepath.Ext 把只有扩展名的文件名整个当扩展名
	}
	for name, want := range cases {
		if got := extBadge(name); got != want {
			t.Errorf("extBadge(%q) = %q， want %q", name, got, want)
		}
	}
}

// TestCaptureFilePasteNeedsClipCache：剪贴板缓存没说有文件时不读剪贴板、不拦截——
// 逐键输入永远不该被当成粘贴。
func TestCaptureFilePasteNeedsClipCache(t *testing.T) {
	m, _ := newTestModel(t)
	value := "写给报告.xlsx"
	attached := false
	m.clipKind = clipNone
	if m.captureFilePaste(&value, "写给", func([]string) { attached = true }) || attached || value != "写给报告.xlsx" {
		t.Fatalf("缓存为空时不应拦截：value=%q attached=%v", value, attached)
	}
}

// TestPastedImageNameAndChip 粘贴位图的文件名带年份和时间（入库可区分），chip 上只
// 显示「剪贴板图片」、时间挪到副文案；别的图片文件名原样显示。
func TestPastedImageNameAndChip(t *testing.T) {
	name := pastedImageName()
	short, sub, ok := pastedImageChip(name)
	if !ok || short != pastedImagePrefix || len(sub) != len("12-01 08:54:56") {
		t.Fatalf("粘贴位图 %q 的 chip 文案应为「%s」+ 时间，得到 %q / %q（ok=%v）", name, pastedImagePrefix, short, sub, ok)
	}
	if _, _, ok := pastedImageChip("汕尾主配网账号.png"); ok {
		t.Fatal("普通图片文件名不应被当成粘贴位图")
	}
	if _, _, ok := pastedImageChip(pastedImagePrefix + " 不是时间.png"); ok {
		t.Fatal("前缀对不上时间的文件名不应被当成粘贴位图")
	}
	m, _ := newTestModel(t)
	m.stage(stagedItem{kind: stagedPNG, name: name, png: []byte("x")})
	if item := m.staging[0]; item.short != pastedImagePrefix || item.sub == "" || item.removeLabel != "移除附件 "+name {
		t.Fatalf("暂存项应带短名、时间副文案和完整可达名：%+v", item)
	}
}
