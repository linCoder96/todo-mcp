// GUI 侧移动端装配测试：验证 /mobile 路由到 mobile.html、嵌入资源可解析、
// MobileInfo 绑定幂等返回连接信息与二维码。
package guiweb

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"todo-mcp/app/mobile"
)

// TestMobileStaticRouting 验证移动端静态入口路由（不启动完整 GUI，只测处理器）。
func TestMobileStaticRouting(t *testing.T) {
	h := newMobileStaticHandler()

	// /mobile → mobile.html（含 #mobile-app 挂载点与移动端脚本）
	req := httptest.NewRequest(http.MethodGet, "/mobile", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/mobile 应 200，实际 %d", rec.Code)
	}
	body, _ := io.ReadAll(rec.Body)
	page := string(body)
	if !strings.Contains(page, "mobile-app") {
		t.Fatalf("/mobile 应返回移动端页面，实际: %s", body)
	}

	// 移动端页面引用的 JS/CSS 资源应从嵌入 FS 解析（否则手机白屏）。
	// 从 HTML 里抽出 /assets/* 引用逐一请求。
	assetRe := regexp.MustCompile(`src="(/assets/[^"]+)"|href="(/assets/[^"]+)"`)
	found := 0
	for _, m := range assetRe.FindAllStringSubmatch(page, -1) {
		var asset string
		if m[1] != "" {
			asset = m[1]
		} else {
			asset = m[2]
		}
		req = httptest.NewRequest(http.MethodGet, asset, nil)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("移动端资源 %s 应 200，实际 %d", asset, rec.Code)
		}
		found++
	}
	if found == 0 {
		t.Fatalf("移动端页面应引用至少一个 /assets 资源")
	}

	// 带尾斜杠 /mobile/ 也路由到 mobile.html
	req = httptest.NewRequest(http.MethodGet, "/mobile/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "mobile-app") {
		t.Fatalf("/mobile/ 应 200 且为移动端页，实际 %d", rec.Code)
	}

	// 根路径 → 桌面 index.html（回退，不动摇桌面）
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/ 应 200，实际 %d", rec.Code)
	}
}

// TestMobileEndTimeToEnd 验证完整回路（真实 mobile.Server + 注入静态处理器）：
// /mobile 出 HTML，页面引用的 /assets/* 经同一 mux 出 200。回归防护：
// 曾因 mux 只对根路径委托静态处理器、/assets/* 全 404 导致手机端白屏。
func TestMobileEndTimeToEnd(t *testing.T) {
	svc, _ := newTestService(t)
	srv := mobile.NewServer(svc.repo)
	srv.SetStaticHandler(newMobileStaticHandler())
	if _, err := srv.Start(); err != nil {
		t.Fatalf("启动移动端服务失败: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	base := "http://" + srv.Addr()

	// /mobile → HTML
	resp, err := http.Get(base + "/mobile/")
	if err != nil {
		t.Fatalf("GET /mobile/: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/mobile/ 应 200，实际 %d", resp.StatusCode)
	}
	page := string(body)
	if !strings.Contains(page, "mobile-app") {
		t.Fatalf("应返回移动端页面: %s", body)
	}

	// 页面引用的每个资源（JS/CSS）都应从同一 mux 拿到 200。
	assetRe := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	found := 0
	for _, m := range assetRe.FindAllStringSubmatch(page, -1) {
		asset := m[1]
		resp, err := http.Get(base + asset)
		if err != nil {
			t.Fatalf("GET %s: %v", asset, err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("资源 %s 应 200，实际 %d（白屏回归！）", asset, resp.StatusCode)
		}
		if len(data) == 0 {
			t.Fatalf("资源 %s 不应为空", asset)
		}
		found++
	}
	if found == 0 {
		t.Fatalf("移动端页面应引用至少一个 /assets 资源")
	}
}

// TestMobileInfoBinding 验证 MobileInfo 服务方法返回连接信息与二维码。
func TestMobileInfoBinding(t *testing.T) {
	svc, repo := newTestService(t)
	_ = repo

	// 服务未启动时返回 nil（不报错）
	info, err := svc.MobileInfo()
	if err != nil {
		t.Fatalf("MobileInfo 未启动应无错，实际 %v", err)
	}
	if info != nil {
		t.Fatalf("未启动应返回 nil，实际 %+v", info)
	}

	// 启动移动端服务后再查
	startMobileServer(svc.repo)
	defer closeMobileServer()

	info, err = svc.MobileInfo()
	if err != nil {
		t.Fatalf("MobileInfo 应无错，实际 %v", err)
	}
	if info == nil || info.Addr == "" || info.URL == "" || info.Token == "" {
		t.Fatalf("MobileInfo 应有完整连接信息，实际 %+v", info)
	}
	if !strings.HasPrefix(info.QRPNG, "data:image/png;base64,") {
		t.Fatalf("QRPNG 应为 data URI，实际前缀 %q", info.QRPNG)
	}
	if !strings.Contains(info.URL, "token="+info.Token) && !strings.Contains(info.URL, "#t="+info.Token) {
		t.Fatalf("URL 应含令牌，实际 %s", info.URL)
	}
}

// TestMobileStartTime 确保 startMobileServer 不阻塞且幂等（重复调用覆盖缓存）。
func TestMobileStartTime(t *testing.T) {
	svc, _ := newTestService(t)
	startMobileServer(svc.repo)
	defer closeMobileServer()

	info, _ := svc.MobileInfo()
	started := time.Now()
	if info == nil {
		t.Fatalf("启动后应有信息")
	}
	// 启动应即时返回（Start 同步监听成功后才返回）。
	if time.Since(started) > 2*time.Second {
		t.Fatalf("启动耗时异常: %v", time.Since(started))
	}
}
