// Package update 应用内更新：检查最新发布版本（默认 CNB 镜像，失败回落 GitHub）、
// 下载 Windows zip 资产、自替换 exe 并延迟重启。纯 Go（net/http + archive/zip），零新依赖，
// 不 import wails —— 事件出口由 guiweb 装配注入（同 app/ai 形态）。
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

	// ReleasePage 「打开下载页」地址（GitHub 侧；CNB 侧见 cnbBase）。
	ReleasePage = "https://github.com/" + RepoOwner + "/" + RepoName + "/releases/latest"

	apiBase = "https://api.github.com"

	// cnbRepo / cnbBase CNB 镜像仓库：检查与下载的默认源（国内直连快、无限流），
	// 失败再回落 GitHub。CNB 的 OpenAPI 对未登录请求一律拒绝，而网页路由匿名可用，
	// 故走 /-/releases/latest 的 307 跳到 tag 页、资产地址按规则推导。
	cnbRepo = "progowner/todo-mcp"
	cnbBase = "https://cnb.cool/" + cnbRepo

	// exeName release zip 包内的可执行文件名（与 workflow 的 BIN 一致）。
	exeName = "todo-mcp.exe"
)

// Executor 启动外部命令（注入以便测试断言重启命令构造）。
type Executor func(name string, args []string, dir string) error

// Status 一次检查的结果（wire 到前端设置页「关于与更新」卡片）。
type Status struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	HasUpdate   bool   `json:"has_update"`
	Notes       string `json:"notes"`
	DownloadURL string `json:"download_url"` // Windows zip 资产；空表示该版本暂无匹配资产
	// DownloadFallback 备选下载地址（主源断流/404 时重试）：检查走 CNB 时指向
	// GitHub 直链，回落 GitHub 检查时指向 CNB 直链——保证「先从 CNB 下载，再走
	// GitHub」在两端任一侧故障时都还有第二条腿。
	DownloadFallback string `json:"download_fallback"`
	AssetSize        int64  `json:"asset_size"`
	CanInstall       bool   `json:"can_install"` // 仅 Windows 支持应用内安装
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

// Check 检查最新发布版本：默认先查 CNB 镜像（国内直连快），失败回落 GitHub Releases。
// current 为注入的当前版本；本地构建（-X 未注入）为空串，按「未知版本」处理——仍可
// 检查与安装最新发布版本（安装后即为带版本号的正式构建），Status.Current 回显空串，
// 由前端标注「本地构建」。
func Check(ctx context.Context, current string) (*Status, error) {
	st, cnbErr := checkCNB(ctx, nil, current)
	if cnbErr == nil {
		log.Printf("UPDATE check source=cnb latest=%s", st.Latest)
		return st, nil
	}
	log.Printf("UPDATE check cnb 失败，回落 GitHub: %v", cnbErr)
	st, ghErr := checkAt(ctx, nil, apiBase, current)
	if ghErr == nil {
		log.Printf("UPDATE check source=github latest=%s", st.Latest)
		return st, nil
	}
	return nil, fmt.Errorf("CNB 检查失败（%v）；GitHub 回落失败（%v）", cnbErr, ghErr)
}

// checkCNB 以固定 CNB 镜像为源的检查入口。
func checkCNB(ctx context.Context, client *http.Client, current string) (*Status, error) {
	return checkCNBAt(ctx, client, cnbBase, current)
}

// checkCNBAt 可注入基址的 CNB 检查实现（测试用 httptest）。
// 版本取自 /-/releases/latest 的重定向 Location（…/releases/tag/<tag>）；
// Windows zip 资产名可推导，HEAD 一次拿大小。CNB 无匿名说明接口，Notes 留空，
// 前端在说明为空时不渲染该块。
func checkCNBAt(ctx context.Context, client *http.Client, baseURL, current string) (*Status, error) {
	if client == nil {
		client = defaultHTTPClient()
	}
	base := strings.TrimSuffix(baseURL, "/")
	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/-/releases/latest", nil)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败: %w", err)
	}
	req.Header.Set("User-Agent", "todo-mcp-updater")
	resp, err := noFollow.Do(req)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败（CNB 不可达）: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusMultipleChoices || resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("检查更新失败（CNB）: HTTP %d", resp.StatusCode)
	}
	tag := tagFromRedirect(resp.Header.Get("Location"))
	if tag == "" {
		return nil, errors.New("检查更新失败（CNB）: 重定向里没有版本号")
	}

	st := &Status{
		Current:    current,
		Latest:     tag,
		HasUpdate:  CompareVersion(tag, current) > 0,
		CanInstall: runtime.GOOS == "windows",
	}
	cnbURL := cnbAssetURLAt(base, tag)
	if size, ok := headSize(ctx, client, cnbURL); ok {
		st.DownloadURL = cnbURL
		st.AssetSize = size
		st.DownloadFallback = githubAssetURL(tag)
	} else {
		// CNB 没挂这个资产：直接用 GitHub 直链，别让版本信息白查。
		st.DownloadURL = githubAssetURL(tag)
	}
	return st, nil
}

// githubAssetURL GitHub 侧资产直链（release.yml 命名固定，可确定性拼出）。
func githubAssetURL(tag string) string {
	return "https://github.com/" + RepoOwner + "/" + RepoName + "/releases/download/" + tag + "/" + windowsAssetName(tag)
}

// cnbAssetURL 固定 CNB 镜像下的资产直链。
func cnbAssetURL(tag string) string {
	return cnbAssetURLAt(cnbBase, tag)
}

// cnbAssetURLAt 指定基址的 CNB 资产直链（与前端「下载页」字面量同一仓库，
// 改仓库名时两处一起改）。
func cnbAssetURLAt(base, tag string) string {
	return strings.TrimSuffix(base, "/") + "/-/releases/download/" + tag + "/" + windowsAssetName(tag)
}

// tagFromRedirect 从 …/releases/tag/<tag> 形式的 Location 里取 tag（query 截断）。
func tagFromRedirect(location string) string {
	const marker = "/releases/tag/"
	i := strings.LastIndex(location, marker)
	if i < 0 {
		return ""
	}
	tag := location[i+len(marker):]
	if q := strings.IndexAny(tag, "?#"); q >= 0 {
		tag = tag[:q]
	}
	tag = strings.Trim(tag, "/")
	if !strings.HasPrefix(tag, "v") {
		return ""
	}
	return tag
}

// headSize 跟随重定向做一次 HEAD，取资产字节数（拿不到长度按 0，进度条转不定态）。
func headSize(ctx context.Context, client *http.Client, url string) (int64, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("User-Agent", "todo-mcp-updater")
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	if resp.ContentLength < 0 {
		return 0, true
	}
	return resp.ContentLength, true
}

// windowsAssetName release 里 Windows zip 资产的固定命名（与 release.yml 一致）。
func windowsAssetName(tag string) string {
	return fmt.Sprintf("todo-mcp-%s-windows-%s.zip", tag, runtime.GOARCH)
}

// checkAt 可注入 API 基址的检查实现（测试用 httptest 指向本地服务）。
func checkAt(ctx context.Context, client *http.Client, baseURL, current string) (*Status, error) {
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
	wantName := windowsAssetName(rel.TagName)
	for _, a := range rel.Assets {
		if a.Name == wantName {
			st.DownloadURL = a.DownloadURL
			st.AssetSize = a.Size
			// GitHub 检查成功也给出 CNB 备源（国内直连更稳）。
			st.DownloadFallback = cnbAssetURL(rel.TagName)
			break
		}
	}
	return st, nil
}

// defaultHTTPClient 15s 超时（GitHub API 通常 <1s，给足余量；下载另用同款）。
func defaultHTTPClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second}
}
