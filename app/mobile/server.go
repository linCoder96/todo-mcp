// Package mobile 是移动端扫码访问的局域网 HTTP 服务（2026-12-10）。
//
// 桌面 GUI 进程启动一个监听局域网地址的独立 HTTP server：静态页（移动端
// 独立入口，非 Wails 页面）+ JSON API（复用 app/store，与桌面共用同一
// SQLite）。手机浏览器没有 Wails runtime，故移动端不依赖任何 wails 绑定，
// 走纯 fetch；读写与桌面同进程同库，天然一致（无需 2 秒探测）。
//
// 安全：访问令牌（crypto/rand）配对持久化（guiweb 落 store 的 mobile_config
// 表，重启复用），所有 API 请求须携带（Authorization: Bearer <token> 或
// ?token=）；静态页 URL 里已带 token，手机扫码打开即携带。无令牌返回 401，
// 防同网段其它设备改数据；怀疑泄露可在设置页重新生成（旧 URL 立即失效）。
//
// 红线：本包只依赖 app/store（不变层）、app/ai（提取核心）与标准库，
// 不依赖任何 GUI/wails API（严禁 import app/guiweb）；MCP 模式（--mcp）
// 不启动本服务。
package mobile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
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

	// bindHost 监听绑定的主机部分（空 = 所有网卡，正式运行必须如此，手机才能
	// 连上）。测试设为 "127.0.0.1" 只绑回环：一是不让测试二进制触发 Windows
	// 防火墙弹窗（每次 go test 都编译到新的随机临时目录，防火墙每次当作新
	// 程序拦全接口监听），二是测试本就走回环连接。
	bindHost string

	// staticHandler 提供移动端静态文件（由 guiweb 注入，见 guiweb/mobile.go）。
	// 非 nil 时 / 与 /mobile/ 委托给它；仅测试可直接设为 nil。
	staticHandler http.Handler

	// chatEngine 提供移动端 AI 聊天的生成能力（由 guiweb 注入，见
	// guiweb/mobile_chat.go）。nil 时聊天端点返回 501（独立测试场景）。
	chatEngine ChatEngine
}

// Info 是对外暴露的连接信息（供 GUI 设置页展示二维码）。
type Info struct {
	Addr  string `json:"addr"`  // 实际监听地址 host:port
	Port  int    `json:"port"`  // 实际监听端口（调用方持久化配对用）
	URL   string `json:"url"`   // 首选访问 URL（已含 token）
	Token string `json:"token"` // 访问令牌
	// URLs 是本机所有可扫码的候选 URL（含首选）：一个网卡一个候选，供设置页
	// 在首选 IP 不可达时切换（如 Wi-Fi 与有线并存、Hyper-V 虚拟网卡干扰）。
	URLs []string `json:"urls,omitempty"`
}

// NewServer 构造服务；不监听，调用方随后 Start / StartWith。
// 监听绑定主机默认所有网卡（手机需连上）；TODOMCP_MOBILE_BIND 可覆盖（测试
// 设 127.0.0.1 只绑回环：走回环连接，且不让测试二进制触发 Windows 防火墙
// 弹窗——每次 go test 编译到新的随机临时目录，全接口监听会被当新程序拦）。
func NewServer(repo *store.TaskRepo) *Server {
	return &Server{repo: repo, bindHost: os.Getenv("TODOMCP_MOBILE_BIND")}
}

// Start 在 0.0.0.0:0 上监听（自动分配空闲端口）并启动 HTTP 服务，令牌新生成。
// 等价于 StartWith("", 0)；独立测试与「配对不可用兜底」用。
// 返回实际监听地址与连接信息；失败返回错误（不 panic）。
func (s *Server) Start() (*Info, error) {
	return s.listen("", 0)
}

// StartWith 以给定令牌与优先端口启动（配对持久化，2026-12-10）：重启后
// token+端口不变，URL 稳定，手机扫码一次长期可用。
//   - token 空 = 生成新令牌（首启）；非空原样使用（含历史库里的令牌）。
//   - port>0 = 先试固定端口，被占（或非法）回退随机端口——URL 变了但配对
//     仍成立，调用方按 Info.Port 回写持久化。
func (s *Server) StartWith(token string, port int) (*Info, error) {
	return s.listen(token, port)
}

// Regenerate 重新生成访问令牌并重启监听（设置页「重新生成令牌」）：
// 旧 URL/二维码立即失效；端口优先沿用当前端口（刚释放，重绑一般成功，
// 被抢则回退随机端口）。未启动过时等同 Start。
func (s *Server) Regenerate() (*Info, error) {
	prefer := 0
	if s.ln != nil {
		if _, p := splitHostPort(s.ln.Addr().String()); p != "" {
			if n, err := strconv.Atoi(p); err == nil {
				prefer = n
			}
		}
		// 直接关监听器释放端口（在途请求随连接断开；单用户桌面场景可接受），
		// 旧 httpd.Serve 因监听关闭自然退出。
		_ = s.ln.Close()
		s.ln = nil
	}
	return s.listen("", prefer)
}

// listen 是 Start/StartWith/Regenerate 的公共路径：确定令牌 → 监听（优先
// preferPort，不可用回退随机端口）→ 构造候选 URL → 起服务 goroutine。
func (s *Server) listen(token string, preferPort int) (*Info, error) {
	if strings.TrimSpace(token) == "" {
		var err error
		token, err = newToken()
		if err != nil {
			return nil, err
		}
	}
	s.token = token
	s.started = time.Now()

	// 优先固定端口（配对复用）；短暂重试后仍不可用才回退随机端口。
	// 刚 Close 的监听器端口在部分平台（macOS/Linux 实测）不会立即可重绑——
	// 内核释放有毫秒级延迟，且与 TIME_WAIT 无关（SO_REUSEADDR 实测不解决）。
	// 重启复用同一端口是配对持久化的核心承诺，值得为此等一小会；超时回退后
	// 调用方按返回的实际端口回写持久化，语义不变。
	// 绑定主机取 s.bindHost（空=所有网卡；测试=127.0.0.1，避免防火墙弹窗）。
	host := s.bindHost
	var ln net.Listener
	if preferPort > 0 {
		deadline := time.Now().Add(500 * time.Millisecond)
		for {
			if l, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, preferPort)); err == nil {
				ln = l
				break
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if ln == nil {
		var err error
		ln, err = net.Listen("tcp", host+":0")
		if err != nil {
			return nil, fmt.Errorf("监听局域网端口失败: %w", err)
		}
	}
	// 防御：前一轮监听未关干净时先收掉（正常路径 Regenerate 已关）。
	if s.httpd != nil {
		_ = s.httpd.Close()
	}
	s.ln = ln

	// 端口取自实际监听；host 枚举本机所有可用的局域网 IP（私网优先）。
	_, port := splitHostPort(ln.Addr().String())
	portNum, _ := strconv.Atoi(port)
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
	return &Info{Addr: s.addr, Port: portNum, URL: url, Token: token, URLs: urls}, nil
}

// Addr 返回实际监听地址（未启动时为空串）。
func (s *Server) Addr() string {
	return s.addr
}

// Port 返回实际监听端口（未启动时为 0）。
func (s *Server) Port() int {
	if s.ln == nil {
		return 0
	}
	_, p := splitHostPort(s.ln.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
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

// SetChatEngine 注入 AI 聊天生成引擎（由 guiweb 调用；测试可注入 fake）。
// 未注入时聊天端点返回 501，其余 /api/* 不受影响。
func (s *Server) SetChatEngine(e ChatEngine) {
	s.chatEngine = e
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

// virtualIfaceKeywords 虚拟网卡接口名关键词（小写子串匹配）。这些网卡的私网
// 地址（Hyper-V Default Switch 的 172.x、VMware/VirtualBox 主机网卡、容器
// 网桥、蓝牙/热点虚拟适配器）手机不可达，若不排除会被当首选二维码——
// 实测本机 InterfaceAddrs 顺序里 vEthernet 172.29.208.1 排在 WLAN 前。
var virtualIfaceKeywords = []string{
	"vethernet", "hyper-v", "virtualbox", "vbox", "vmware", "vmnet",
	"docker", "br-", "veth", "virbr", "podman", "wsl", "utun", "tun", "tap",
	"loopback", "bluetooth", "蓝牙", "本地连接*", "local area connection*",
	"teredo", "isatap",
}

// isVirtualIface 判断接口名是否属于常见虚拟网卡。
func isVirtualIface(name string) bool {
	lower := strings.ToLower(name)
	for _, kw := range virtualIfaceKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// defaultRouteIP 返回默认路由出接口的本机 IPv4（UDP dial 只查路由表不发包）。
// 无默认路由（离线局域网）返回空串。
func defaultRouteIP() string {
	conn, err := net.DialTimeout("udp4", "8.8.8.8:80", 200*time.Millisecond)
	if err != nil {
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return ""
}

// lanIPs 枚举本机所有可扫码的局域网 IPv4：跳过虚拟网卡与链路本地地址，
// 默认路由出接口地址置顶（手机同 WiFi 必达），其余私网（10/8、172.16/12、
// 192.168/16）优先、公网兜底。返回空 = 无可用地址。
func lanIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	primary := defaultRouteIP()
	var priv, pub []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isVirtualIface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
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
			ip := ip4.String()
			if ip4[0] == 10 || (ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) || (ip4[0] == 192 && ip4[1] == 168) {
				priv = append(priv, ip)
			} else {
				pub = append(pub, ip)
			}
		}
	}
	candidates := append(priv, pub...)
	if primary != "" {
		// 默认路由出接口地址置顶（仅当它在候选中——默认路由若落在被跳过的
		// VPN/虚拟网卡上，primary 不可达，不能推上首选）；其余顺序不变。
		for i, ip := range candidates {
			if ip == primary {
				ordered := make([]string, 0, len(candidates))
				ordered = append(ordered, primary)
				ordered = append(ordered, candidates[:i]...)
				ordered = append(ordered, candidates[i+1:]...)
				return ordered
			}
		}
	}
	return candidates
}
