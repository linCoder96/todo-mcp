// Package update 应用内更新：检查 GitHub Releases 最新版本、下载 Windows
// zip 资产、自替换 exe 并延迟重启。纯 Go（net/http + archive/zip），零新依赖，
// 不 import wails —— 事件出口由 guiweb 装配注入（同 app/ai 形态）。
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// RepoOwner / RepoName 更新源仓库（资产由 .github/workflows/release.yml 产出）。
	RepoOwner = "linCoder96"
	RepoName  = "todo-mcp"

	// ReleasePage 「打开下载页」地址（非 Windows 平台或下载 URL 缺失时使用）。
	ReleasePage = "https://github.com/" + RepoOwner + "/" + RepoName + "/releases/latest"

	apiBase = "https://api.github.com"

	// exeName release zip 包内的可执行文件名（与 workflow 的 BIN 一致）。
	exeName = "todo-mcp.exe"
)

// ErrDevBuild 本地构建（-X main.version 未注入）无法判断版本，拒绝检查。
// 检查入口先于任何网络请求返回该错误，保证开发构建零网络开销。
var ErrDevBuild = errors.New("开发构建，无法检查更新")

// Executor 启动外部命令（注入以便测试断言重启命令构造）。
type Executor func(name string, args []string, dir string) error

// Status 一次检查的结果（wire 到前端设置页「关于与更新」卡片）。
type Status struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	HasUpdate   bool   `json:"has_update"`
	Notes       string `json:"notes"`
	DownloadURL string `json:"download_url"` // Windows zip 资产；空表示该版本暂无匹配资产
	AssetSize   int64  `json:"asset_size"`
	CanInstall  bool   `json:"can_install"` // 仅 Windows 支持应用内安装
}

// CompareVersion 比较两个 vX.Y.Z 标签：a<b 返回 -1、相等 0、a>b 返回 1。
// 缺位补零（v1 == v1.0.0）；数字逐段比较（v0.10.0 > v0.9.0，非字典序）；
// 非数字段按 0 处理且不 panic（确定性兜底）。
func CompareVersion(a, b string) int {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

// parseVersion 解析 vX.Y.Z 为三段数字（预发布后缀/非法内容按截断或 0 处理）。
func parseVersion(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	var out [3]int
	for i, part := range strings.SplitN(v, ".", 3) {
		// 只取数字前缀："0-rc1" → 0，剩余交给后续段。
		digits := part
		for j, r := range part {
			if r < '0' || r > '9' {
				digits = part[:j]
				break
			}
		}
		out[i], _ = strconv.Atoi(digits)
	}
	return out
}

// Check 检查 GitHub Releases 最新版本。current 为注入的当前版本（本地构建为空）。
func Check(ctx context.Context, current string) (*Status, error) {
	return checkAt(ctx, nil, apiBase, current)
}

// checkAt 可注入 API 基址的检查实现（测试用 httptest 指向本地服务）。
func checkAt(ctx context.Context, client *http.Client, baseURL, current string) (*Status, error) {
	if current == "" {
		return nil, ErrDevBuild
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	url := strings.TrimSuffix(baseURL, "/") + "/repos/" + RepoOwner + "/" + RepoName + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "todo-mcp-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败（网络不可达）: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("GitHub API 访问受限（可能触发频率限制），稍后再试: HTTP %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("检查更新失败: HTTP %d", resp.StatusCode)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		Assets  []struct {
			Name        string `json:"name"`
			Size        int64  `json:"size"`
			DownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析更新信息失败: %w", err)
	}
	if rel.TagName == "" {
		return nil, errors.New("检查更新失败: 响应缺少版本号")
	}

	st := &Status{
		Current:    current,
		Latest:     rel.TagName,
		Notes:      rel.Body,
		HasUpdate:  CompareVersion(rel.TagName, current) > 0,
		CanInstall: runtime.GOOS == "windows",
	}
	// 选 Windows 资产（release.yml 命名：todo-mcp-<tag>-windows-<arch>.zip）。
	wantName := fmt.Sprintf("todo-mcp-%s-windows-%s.zip", rel.TagName, runtime.GOARCH)
	for _, a := range rel.Assets {
		if a.Name == wantName {
			st.DownloadURL = a.DownloadURL
			st.AssetSize = a.Size
			break
		}
	}
	return st, nil
}

// defaultHTTPClient 15s 超时（GitHub API 通常 <1s，给足余量；下载另用同款）。
func defaultHTTPClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second}
}
