// GUI 模式装配入口：Wails v3 壳——窗口 + store 绑定 + 2 秒外部写入探测 +
// 附件流式路由 + 原生文件拖放转发。单实例、托盘在后续里程碑补齐。
package guiweb

import (
	"embed"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"todo-mcp/app/store"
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

// attachmentRouter 在静态资源前拦截 /attachment/<kind>/<taskID>/<storedName>，
// 从磁盘流式回附件（图片缩略图 / 文件下载），避免二进制走 bindings 的
// base64 往返。其余路径交给 bundled 资源服务。
type attachmentRouter struct {
	svc  *TaskService
	next http.Handler
}

func (h *attachmentRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/attachment/") {
		h.next.ServeHTTP(w, r)
		return
	}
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

// Run 启动 GUI（web 版）。数据目录解析沿用 store.Open（os.UserConfigDir），
// 与旧 GUI、MCP 模式一致；测试时以 APPDATA 环境变量重定向。
func Run() {
	bootLog("process-start")

	db, err := store.Open()
	if err != nil {
		log.Printf("打开数据库失败: %v", err)
		return
	}
	defer db.Close()
	bootLog("db-opened")

	repo := store.NewTaskRepo(db)
	svc := NewTaskService(repo, bootAt)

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
	})
	// 写入广播：事件循环启动后由服务调用。
	svc.notify = func() { app.Event.Emit("tasks:changed") }

	// 外部写入同步：与旧 GUI 同一套 2 秒 data_version 探测（app/gui/sync.go），
	// MCP 进程写入后窗口无需焦点即重查。Emit 线程安全（examples/events 同款
	// 「goroutine 里 Emit」形态）。
	stop := make(chan struct{})
	defer close(stop)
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
	})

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

	bootLog("pre-run")
	if err := app.Run(); err != nil {
		log.Printf("应用退出: %v", err)
	}
}
