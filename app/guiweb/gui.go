// GUI 模式装配入口：Wails v3 壳——窗口 + store 绑定 + 2 秒外部写入探测 +
// 附件流式路由 + 原生文件拖放转发 + 单实例防多开 + 托盘常驻。
package guiweb

import (
	"embed"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"todo-mcp/app/store"
	"todo-mcp/app/update"
	"todo-mcp/assets"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:dist
var embeddedAssets embed.FS

// bootAt 进程启动时刻，BOOT 日志基准（冷启动测量埋点保留）。
var bootAt = time.Now()

func bootLog(name string) {
	log.Printf("BOOT %s at %dms", name, time.Since(bootAt).Milliseconds())
}

// activeWindow 返回当前主窗口（单实例二次启动唤起用）。app.Window 为 nil 安全。
// 用原子指针避免数据竞争：Run 在 app.Run() 前写、OnSecondInstanceLaunch 回调在
// 事件循环线程读。
var mainWin atomic.Pointer[application.WebviewWindow]

func activeWindow() *application.WebviewWindow {
	return mainWin.Load()
}

// attachmentRouter 在静态资源前拦截 /attachment/<kind>/<taskID>/<storedName>，
// 从磁盘流式回附件（图片缩略图 / 文件下载），避免二进制走 bindings 的
// base64 往返。其余路径交给 bundled 资源服务。
type attachmentRouter struct {
	svc  *TaskService
	next http.Handler
}

func (h *attachmentRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/attachment/"):
		h.serveAttachment(w, r)
	case strings.HasPrefix(path, "/notefile/"):
		h.serveNoteFile(w, r)
	case strings.HasPrefix(path, "/chat-attachment/"):
		h.serveChatAttachment(w, r)
	default:
		h.next.ServeHTTP(w, r)
	}
}

// serveAttachment 处理 /attachment/<kind>/<taskID>/<storedName>：从磁盘
// 流式回附件（图片缩略图 / 文件下载），避免二进制走 bindings 的 base64 往返。
func (h *attachmentRouter) serveAttachment(w http.ResponseWriter, r *http.Request) {
	// path 形如 /attachment/<kind>/<taskID>/<storedName>，storedName 由本应用
	// 写入（uuid+ext），分段解析并拒绝越界（.. / 空段）。
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 {
		http.NotFound(w, r)
		return
	}
	kind, taskID, storedName := parts[1], parts[2], parts[3]
	if storedName == "" || strings.Contains(storedName, "..") || strings.Contains(storedName, "/") {
		http.NotFound(w, r)
		return
	}
	path, err := h.svc.AttachmentPath(kind, taskID, storedName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(storedName))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	if kind == "file" {
		// 文件附件以「下载」语义提供；图片内联展示。
		w.Header().Set("Content-Disposition", "attachment")
	}
	http.ServeFile(w, r, path) // 自带 ETag/Range/续传
}

// serveNoteFile 处理 /notefile/<相对路径>：笔记内嵌资源（assets/ 图片等）
// 与图片预览，路径逐段校验且必须落在当前笔记目录内。
func (h *attachmentRouter) serveNoteFile(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/notefile/")
	path, err := h.svc.NoteFilePath(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(path))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	http.ServeFile(w, r, path)
}

// serveChatAttachment 处理 /chat-attachment/<sessionID>/<storedName>：聊天
// 附件回放（图片/文本），存储名由应用生成，拒绝越界。
func (h *attachmentRouter) serveChatAttachment(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/chat-attachment/"), "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	sessionID, storedName := parts[0], parts[1]
	if sessionID == "" || storedName == "" ||
		sessionID != filepath.Base(sessionID) || strings.Contains(sessionID, "..") ||
		storedName != filepath.Base(storedName) || strings.Contains(storedName, "..") {
		http.NotFound(w, r)
		return
	}
	path, err := h.svc.repo.ChatAttachmentPath(sessionID, storedName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(storedName))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	http.ServeFile(w, r, path)
}

// Run 启动 GUI（web 版）。version 由 main 包 -X main.version 注入（本地构建设为空），
// 供「关于与更新」识别升级。数据目录解析沿用 store.Open（os.UserConfigDir），
// 与旧 GUI、MCP 模式一致；测试时以 APPDATA 环境变量重定向。
func Run(version string) {
	bootLog("process-start")

	// 更新后首次启动：清理上一版 exe 残留（<exe>.old；失败静默，下次再清）。
	if exe, err := os.Executable(); err == nil {
		update.CleanupOld(exe)
	}

	db, err := store.Open()
	if err != nil {
		log.Printf("打开数据库失败: %v", err)
		return
	}
	defer db.Close()
	bootLog("db-opened")

	repo := store.NewTaskRepo(db)
	svc := NewTaskService(repo, bootAt)
	svc.appVersion = version
	// AI 技能目录（<数据目录>/skills）：定位失败只损失技能功能，不阻断启动。
	if dir, err := store.DataDir(); err == nil {
		svc.skillsDir = filepath.Join(dir, "skills")
	} else {
		log.Printf("定位 AI 技能目录失败（技能功能不可用）: %v", err)
	}

	// 移动端扫码访问：局域网服务（自动端口），注入移动端静态处理器。
	// 与托盘常驻同生命周期（关窗隐藏时进程仍活，扫码继续可用）。
	startMobileServer(repo, svc)
	defer closeMobileServer()

	// 每日备份巡检（2026-12-17）：启动后异步补一次到期备份；失败只记 stderr，
	// 不弹窗不打断启动。语义在 store（≥24h 节流由巡检侧判断，见 backup.go）。
	go backupPatrol(repo)

	// 单实例防多开：GUI 分支第一步。二次启动的进程把命令行交给首实例后即退出，
	// 首实例收到通知把主窗口唤到前台（与旧 GUI 的 viva/app/singleinstance 语义同构）。
	app := application.New(application.Options{
		Name: "待办",
		Icon: assets.IconPNG,
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: &attachmentRouter{
				svc:  svc,
				next: application.BundledAssetFileServer(embeddedAssets),
			},
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.todomcp.app",
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if win := activeWindow(); win != nil {
					win.Show()
				}
			},
		},
	})

	// 写入广播：事件循环启动后由服务调用。
	svc.notify = func() { app.Event.Emit("tasks:changed") }

	// 更新安装后的真退出入口（关窗 hook 只隐藏窗口，不走这里）。
	svc.quit = func() { app.Quit() }

	// AI 生成事件出口：与 notify 同一套「goroutine 里 Emit」形态
	//（ai:delta / ai:done / ai:error，见 ai.go）。
	aiEvents = func(event string, payload map[string]any) { app.Event.Emit(event, payload) }

	// 更新事件出口（update:progress / update:done，见 update.go）。
	updateEmit = func(event string, payload map[string]any) { app.Event.Emit(event, payload) }

	// 外部写入同步：与旧 GUI 同一套 2 秒 data_version 探测（app/gui/sync.go），
	// MCP 进程写入后窗口无需焦点即重查。Emit 线程安全（examples/events 同款
	// 「goroutine 里 Emit」形态）。
	stop := make(chan struct{})
	defer close(stop)
	defer aiCancelAll() // 先于 db.Close 收掉生成 goroutine（LIFO）
	go watchExternalWrites(repo, syncInterval, stop, func() {
		log.Printf("SYNC external write detected")
		app.Event.Emit("tasks:changed")
	})

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		bootLog("app-started")
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "待办",
		Width:     880,
		Height:    640,
		MinWidth:  480,
		MinHeight: 360,
		URL:       "/",
		// 原生文件拖放（系统路径；HTML5 drop 在 WebView2 里拿不到 path）。
		EnableFileDrop: true,
		// 语音输入：显式授权麦克风（不弹系统提示，webview 内 getUserMedia 直通）。
		// 2026-12-10 spike 实测：WebView2 下 wails.localhost 是安全上下文，授权后
		// getUserMedia 拿到真实麦克风流、webkitSpeechRecognition 可转写中文
		//（详见 memory 语音 spike）。Linux WebKitGTK 无 SpeechRecognition，前端
		// 按特性探测降级（无按钮），macOS WKWebView/Safari 14.1+ 支持。
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone: application.PermissionAllow,
		},
	})
	mainWin.Store(win)

	// 关闭窗口 = 隐藏到托盘（design-viva.md §7.1）：在 WindowClosing 上挂一个
	// hook——hook 先于内部默认关闭监听器执行，Cancel() 后默认监听器不跑，窗口
	// 不真正关闭。仅托盘菜单「退出」调 app.Quit 真正结束进程。仅托盘常驻开启时生效。
	if trayEnabled() {
		win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
			event.Cancel()
			win.Hide()
		})
	}

	// 拖放转发：落点 DOM 归属 + 文件路径一并广播给前端（详情抽屉的附件区
	// 以 data-dropzone 标记目标，与旧 GUI 的 FileDrop 语义同构）。
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		files := event.Context().DroppedFiles()
		if len(files) == 0 {
			return
		}
		target := ""
		if details := event.Context().DropTargetDetails(); details != nil {
			target = details.ElementID
		}
		app.Event.Emit("files-dropped", map[string]any{
			"files":    files,
			"dropZone": target,
		})
	})

	// 托盘常驻：左键切换显示/隐藏，右键原生菜单三项（显示/隐藏/退出）。
	// 关窗即隐藏到托盘，后台仍与 MCP 读写同一库——这是常驻场景的地基。
	if trayEnabled() {
		setupTray(app, win)

		// 到期提醒（方向C1）：托盘常驻模式下后台 ticker 扫进行中任务的到期时间，
		// 即将到期/新逾期经 app.Event.Emit 推给前端 toast 展示（web 版无平台系统
		// 通知 API，故走应用内事件，零平台耦合）。关窗即隐藏时进程仍活，提醒照常。
		go remindLoop(repo, remindInterval, stop, func(r reminder) {
			app.Event.Emit("due:reminder", map[string]string{"title": r.Title, "body": r.Body})
		})
	}

	// 单次定时执行：run_at 到点调起 AI 助手会话（进程活着即生效，不依赖托盘）。
	go scheduleLoop(repo, svc, stop, func(event string, payload map[string]any) {
		app.Event.Emit(event, payload)
	})

	bootLog("pre-run")
	if err := app.Run(); err != nil {
		log.Printf("应用退出: %v", err)
	}
	bootLog("run-returned")
}

// trayEnabled 决定是否开启「关窗隐藏 + 托盘常驻」。默认开（正式构建、正常双击）；
// 设 TODOMCP_NOTRAY=1 关掉——供无头 CDP 核对与自动化测试用（关窗即退出，进程可收尾），
// 正式构建不会设置该变量。
func trayEnabled() bool {
	return os.Getenv("TODOMCP_NOTRAY") == ""
}

// setupTray 建系统托盘图标 + 菜单。左键切换显隐；菜单显示/隐藏/退出。
func setupTray(app *application.App, win *application.WebviewWindow) {
	tray := app.SystemTray.New()
	tray.SetIcon(assets.IconPNG)
	tray.SetTooltip("待办")
	tray.OnClick(func() {
		if win.IsVisible() {
			win.Hide()
		} else {
			win.Show()
		}
	})

	menu := application.NewMenu()
	menu.Add("显示主窗口").OnClick(func(*application.Context) { win.Show() })
	menu.Add("隐藏主窗口").OnClick(func(*application.Context) { win.Hide() })
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
}
