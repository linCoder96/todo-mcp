// 移动端扫码访问的 GUI 侧装配（2026-12-10）：
// 在 Run() 内启动局域网服务（app/mobile），注入移动端静态文件处理器，
// 并生成二维码 PNG 供设置页展示。只依赖 app/store 与嵌入资源，不新增
// GUI 窗口；MCP 模式（--mcp）不进入本文件（Run() 是 GUI 分支）。
package guiweb

import (
	"encoding/base64"
	"log"
	"net/http"

	qrcode "github.com/skip2/go-qrcode"

	"todo-mcp/app/mobile"
	"todo-mcp/app/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// mobileSrv 是当前进程的移动端服务（单实例；Run() 内启动）。
var mobileSrv *mobile.Server

// mobileCache 缓存连接信息与二维码（供 MobileInfo() 幂等返回）。
type mobileInfoCache struct {
	info *mobile.Info
	qr   string // 首选 URL 的二维码 data URI；生成失败为空串
	// qrs 每个候选 URL 的二维码 data URI（与 info.URLs 一一对应）。
	qrs []string
}

var mobileCache *mobileInfoCache

// startMobileServer 启动局域网移动端服务并注入静态处理器与 AI 聊天引擎。
// 配对持久化（2026-12-10）：先读 mobile_config（令牌+端口），重启复用——
// URL 稳定，扫码一次长期可用；首启或端口被占回退时按实际监听结果回写。
// 由 Run() 调用；失败仅记日志（不阻塞 GUI，扫码功能退化）。
func startMobileServer(repo *store.TaskRepo, svc *TaskService) {
	srv := mobile.NewServer(repo)
	srv.SetStaticHandler(newMobileStaticHandler())
	if svc != nil {
		srv.SetChatEngine(&mobileChatEngine{svc: svc})
	}

	token, port := "", 0
	cfg, err := repo.LoadMobileConfig()
	if err != nil {
		// 配对读不出来（理论上只有库损坏）按首启处理：新生成并回写。
		log.Printf("读取移动端配对失败（按未配对处理）: %v", err)
	} else if cfg != nil {
		token, port = cfg.Token, cfg.Port
	}
	info, err := srv.StartWith(token, port)
	if err != nil {
		log.Printf("移动端服务启动失败: %v", err)
		return
	}
	mobileSrv = srv

	// 配对回写：首启（无行）、令牌重发、端口被占回退后与持久化不一致时落库。
	if cfg == nil || cfg.Token != info.Token || cfg.Port != info.Port {
		if err := repo.SaveMobileConfig(&store.MobileConfig{Token: info.Token, Port: info.Port}); err != nil {
			log.Printf("保存移动端配对失败: %v", err)
		}
	}
	setMobileCache(info)
	log.Printf("MOBILE listening %s url=%s", info.Addr, info.URL)
}

// setMobileCache 重建连接信息缓存与二维码（启动与重新生成令牌共用）。
func setMobileCache(info *mobile.Info) {
	qr := encodeQR(info.URL)
	qrs := make([]string, 0, len(info.URLs))
	for _, u := range info.URLs {
		qrs = append(qrs, encodeQR(u))
	}
	mobileCache = &mobileInfoCache{info: info, qr: qr, qrs: qrs}
}

// encodeQR 生成二维码 data URI（失败返回空串，前端按无图兜底）。
func encodeQR(url string) string {
	png, err := qrcode.Encode(url, qrcode.Medium, 220)
	if err != nil {
		log.Printf("生成二维码失败: %v", err)
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// newMobileStaticHandler 提供移动端静态文件：根、/mobile、/mobile/ 均路由到
// /mobile.html（Vite 多入口的移动端产物），其余路径（/assets/*、/wails/*）
// 透传给嵌入资源服务。移动端页面不引用 @wailsio/runtime，纯 fetch。
func newMobileStaticHandler() http.Handler {
	bundled := application.BundledAssetFileServer(embeddedAssets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/mobile", "/mobile/":
			rewritten := r.Clone(r.Context())
			rewritten.URL.Path = "/mobile.html"
			bundled.ServeHTTP(w, rewritten)
		default:
			bundled.ServeHTTP(w, r)
		}
	})
}

// closeMobileServer 关停移动端服务（Run() 的 defer 调用）。
func closeMobileServer() {
	if mobileSrv != nil {
		_ = mobileSrv.Close()
		mobileSrv = nil
	}
}
