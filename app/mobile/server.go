// Package mobile 是移动端扫码访问的局域网 HTTP 服务（2026-12-10）。
//
// 桌面 GUI 进程启动一个监听局域网地址的独立 HTTP server：静态页（移动端
// 独立入口，非 Wails 页面）+ JSON API（复用 app/store，与桌面共用同一
// SQLite）。手机浏览器没有 Wails runtime，故移动端不依赖任何 wails 绑定，
// 走纯 fetch；读写与桌面同进程同库，天然一致（无需 2 秒探测）。
//
// 安全：启动时生成一次性访问令牌（crypto/rand），所有 API 请求须携带
// （Authorization: Bearer <token> 或 ?token=）；静态页 URL 里已带 token，
// 手机扫码打开即携带。无令牌返回 401，防同网段其它设备改数据。
//
// 红线：本包只依赖 app/store（不变层）与标准库，不依赖任何 GUI/wails API，
// MCP 模式（--mcp）不启动本服务。
package mobile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"time"

	"todo-mcp/app/store"
)

// tokenBytes 令牌熵（16 字节 → 32 hex 字符）。
const tokenBytes = 16

// Server 是局域网移动端服务的运行时状态。
type Server struct {
	repo  *store.TaskRepo
	httpd *http.Server
	ln    net.Listener

	token   string
	started time.Time
	addr    string

	// staticHandler 提供移动端静态文件（由 guiweb 注入，见 guiweb/mobile.go）。
	// 非 nil 时 / 与 /mobile/ 委托给它；仅测试可直接设为 nil。
	staticHandler http.Handler
}

// Info 是对外暴露的连接信息（供 GUI 设置页展示二维码）。
type Info struct {
	Addr  string `json:"addr"`  // 实际监听地址 host:port
	URL   string `json:"url"`   // 首选访问 URL（已含 token）
	Token string `json:"token"` // 访问令牌
	// URLs 是本机所有可扫码的候选 URL（含首选）：一个网卡一个候选，供设置页
	// 在首选 IP 不可达时切换（如 Wi-Fi 与有线并存、Hyper-V 虚拟网卡干扰）。
	URLs []string `json:"urls,omitempty"`
}

// NewServer 构造服务；不监听，调用方随后 Start。
func NewServer(repo *store.TaskRepo) *Server {
	return &Server{repo: repo}
}

// Start 在 0.0.0.0:0 上监听（自动分配空闲端口）并启动 HTTP 服务。
// 返回实际监听地址与连接信息；失败返回错误（不 panic）。
func (s *Server) Start() (*Info, error) {
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	s.token = token
	s.started = time.Now()

	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		return nil, fmt.Errorf("监听局域网端口失败: %w", err)
	}
	s.ln = ln

	// 端口取自实际监听；host 枚举本机所有可用的局域网 IP（私网优先）。
	_, port := splitHostPort(ln.Addr().String())
	candidates := lanIPs()
	if len(candidates) == 0 {
		// 兜底：回环（本机自测可用，手机连不上；设置页会给出提示）。
		candidates = []string{"127.0.0.1"}
	}
	urls := make([]string, 0, len(candidates))
	for _, ip := range candidates {
		urls = append(urls, fmt.Sprintf("http://%s:%s/mobile/#t=%s", ip, port, token))
	}
	url := urls[0] // 首选：第一个私网地址（优先 Wi-Fi/有线，非虚拟网卡）
	s.addr = ln.Addr().String()

	s.httpd = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// ListenAndServe 在 goroutine 里跑；启动即监听成功，失败仅发生在 Close 后。
	go func() {
		_ = s.httpd.Serve(ln)
	}()
	return &Info{Addr: s.addr, URL: url, Token: token, URLs: urls}, nil
}

// Addr 返回实际监听地址（未启动时为空串）。
func (s *Server) Addr() string {
	return s.addr
}

// Token 返回访问令牌（未启动时为空串）。
func (s *Server) Token() string {
	return s.token
}

// SetStaticHandler 注入移动端静态文件处理器（由 guiweb 调用；测试可直接
// 用 nil 或不设置——此时 / 返回 404，/api/* 不受影响）。
func (s *Server) SetStaticHandler(h http.Handler) {
	s.staticHandler = h
}

// Close 关停 HTTP 服务与监听。
func (s *Server) Close() error {
	if s.httpd == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpd.Shutdown(ctx)
}

// newToken 生成 hex 编码的随机访问令牌。
func newToken() (string, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成访问令牌失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// splitHostPort 拆分 host:port，容错（无冒号时返回原串与空端口）。
func splitHostPort(addr string) (host, port string) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, ""
	}
	return h, p
}

// firstLanIPv4 保留兼容名（现由 lanIPs 实现）：返回第一个私网地址，找不到空串。
func firstLanIPv4() string {
	ips := lanIPs()
	if len(ips) == 0 {
		return ""
	}
	return ips[0]
}

// lanIPs 枚举本机所有可扫码的局域网 IPv4：私网（10/8、172.16/12、192.168/16）
// 优先，且跳过虚拟网卡常见段（Hyper-V 169.254/16 链路本地、172.x 虚拟交换机
// 由私网判定天然排除部分，但仍可能混入 172.31.x）。返回空 = 无可用地址。
func lanIPs() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var priv, pub []string
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipnet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		// 排除链路本地（169.254.x，APIPA/虚拟网卡）
		if ip4[0] == 169 && ip4[1] == 254 {
			continue
		}
		if ip4[0] == 10 || (ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) || (ip4[0] == 192 && ip4[1] == 168) {
			priv = append(priv, ip4.String())
		} else {
			pub = append(pub, ip4.String())
		}
	}
	// 私网优先；无私网时回退公网地址（VPN 等场景仍可能可达）。
	return append(priv, pub...)
}
