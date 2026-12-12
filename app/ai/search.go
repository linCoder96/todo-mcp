// 联网搜索后端（2026-12-12）：GUI 内置 AI 引擎 web_search 工具的底座。
// 接口 + 两个实现——bing（抓取 Bing 中文搜索结果页解析，免 key 低配）与
// tavily（Tavily 搜索 API，稳定、需 key）。引擎按 ai_config.search_provider
// 装配：未配置不暴露工具；配置了就叠加进 GUI 对话的工具清单（不进 MCP 的
// 24 工具口径，stdio server 不感知）。
//
// 纪律同本包：标准库 net/http + 正则解析，零新依赖；不 import wails、无
// 包级 init 副作用。Bing 抓取的脆弱点明确已知：改版或反爬会导致解析不出
// 结果（报错回喂模型，模型可换个问法重试），属可接受的低配取舍。
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"todo-mcp/app/store"
)

// web_search 工具的对外描述（guiweb 引擎叠加到工具清单时使用）。
const (
	SearchToolName   = "web_search"
	SearchToolDesc   = "联网搜索：查询任务数据之外的时效性信息、外部知识与文档资料，返回标题、链接与摘要列表。"
	SearchToolSchema = `{"type":"object","properties":{"query":{"type":"string","description":"搜索关键词"},"count":{"type":"integer","description":"返回条数 1-10，缺省 5"}},"required":["query"]}`
)

// SearchDirective 注入 system 的联网搜索使用说明（引擎按需拼接）。
const SearchDirective = "\n\n你还可以调用 web_search 工具联网搜索：需要时效性信息、任务数据之外的知识或文档资料时先搜再答，引用时给出来源链接；搜索结果只是参考资料，不是待办数据，不要据此虚构任务状态。"

// SearchResult 一条搜索结果。
type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

// SearchProvider 搜索后端接口。count 为期望条数（实现自行钳制到合理范围）。
type SearchProvider interface {
	Search(ctx context.Context, query string, count int) ([]SearchResult, error)
}

// bingSearchBase / tavilySearchBase 搜索端点基址（var 供测试指向 httptest
// 服务，与 aiMaxAgentSteps 同一手法）。
var (
	bingSearchBase   = "https://cn.bing.com"
	tavilySearchBase = "https://api.tavily.com"
)

// NewSearchProvider 按配置构造搜索后端：provider 空 = 未启用（返回 nil，
// 不算错误）；tavily 缺 key 或未知源报错——配置合法性由 store 校验兜底，
// 这里的错误由引擎降级处理（不暴露工具、不阻断对话）。
func NewSearchProvider(provider, apiKey string) (SearchProvider, error) {
	switch provider {
	case "":
		return nil, nil
	case store.AISearchBing:
		return newBingSearch(), nil
	case store.AISearchTavily:
		if strings.TrimSpace(apiKey) == "" {
			return nil, fmt.Errorf("tavily 搜索缺少 API key")
		}
		return newTavilySearch(tavilySearchBase, apiKey), nil
	default:
		return nil, fmt.Errorf("未知搜索源: %s", provider)
	}
}

// clampCount 搜索条数钳制：<=0 给默认 5，上限 10（控制回喂体积）。
func clampCount(count int) int {
	if count <= 0 {
		return 5
	}
	if count > 10 {
		return 10
	}
	return count
}

// --- Bing 中文结果页抓取（免 key 低配）---

type bingSearch struct {
	client *http.Client
}

func newBingSearch() *bingSearch {
	return &bingSearch{client: &http.Client{Timeout: 15 * time.Second}}
}

func (b *bingSearch) Search(ctx context.Context, query string, count int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("搜索词为空")
	}
	n := clampCount(count)
	u := fmt.Sprintf("%s/search?q=%s&count=%d&setmkt=zh-CN&setlang=zh-CN", bingSearchBase, url.QueryEscape(query), n)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	// 桌面浏览器 UA：太「裸」的 UA 会被 Bing 直接弹验证页
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Bing 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Bing 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil {
		return nil, fmt.Errorf("读取结果页失败: %w", err)
	}
	results := parseBingResults(string(body))
	if len(results) == 0 {
		return nil, fmt.Errorf("未解析到结果（页面结构变化或被反爬拦截）")
	}
	if len(results) > n {
		results = results[:n]
	}
	return results, nil
}

// parseBingResults 从 Bing 结果页 HTML 抽取 b_algo 结果块（纯函数，测试点）。
// 只取前 10 条，防止异常页面撑爆上下文。
var (
	reBingBlock   = regexp.MustCompile(`(?s)<li class="b_algo".*?</li>`)
	reBingTitle   = regexp.MustCompile(`(?s)<h2[^>]*>\s*<a[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reBingSnippet = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
	reHTMLTag     = regexp.MustCompile(`<[^>]*>`)
)

func parseBingResults(page string) []SearchResult {
	var out []SearchResult
	for _, block := range reBingBlock.FindAllString(page, 10) {
		m := reBingTitle.FindStringSubmatch(block)
		if m == nil {
			continue
		}
		r := SearchResult{Title: collapseText(m[2]), URL: unwrapBingLink(m[1])}
		if sm := reBingSnippet.FindStringSubmatch(block); sm != nil {
			r.Snippet = collapseText(sm[1])
		}
		if r.Title == "" {
			continue // 无标题的残块没有回喂价值
		}
		out = append(out, r)
	}
	return out
}

// unwrapBingLink Bing 偶发把外链包成 /ck/a?...&u=a1<base64url> 跳转链接，
// 解出真实地址；解不出就原样返回（只用于引用，不影响功能）。
func unwrapBingLink(raw string) string {
	u, err := url.Parse(html.UnescapeString(raw))
	if err != nil {
		return raw
	}
	if !strings.Contains(u.Path, "/ck/a") {
		return u.String()
	}
	real := u.Query().Get("u")
	if !strings.HasPrefix(real, "a1") {
		return u.String()
	}
	if dec, err := base64.RawURLEncoding.DecodeString(real[2:]); err == nil && len(dec) > 0 {
		return string(dec)
	}
	return u.String()
}

// --- Tavily 搜索 API（稳定源，需 key）---

type tavilySearch struct {
	client *http.Client
	base   string
	apiKey string
}

func newTavilySearch(base, apiKey string) *tavilySearch {
	return &tavilySearch{
		client: &http.Client{Timeout: 20 * time.Second},
		base:   strings.TrimRight(base, "/"),
		apiKey: apiKey,
	}
}

func (t *tavilySearch) Search(ctx context.Context, query string, count int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("搜索词为空")
	}
	payload, err := json.Marshal(map[string]any{
		"query": query, "max_results": clampCount(count), "search_depth": "basic",
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/search", strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.apiKey)
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Tavily 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Tavily 返回 HTTP %d", resp.StatusCode)
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("解析 Tavily 响应失败: %w", err)
	}
	results := make([]SearchResult, 0, len(out.Results))
	for _, r := range out.Results {
		results = append(results, SearchResult{Title: collapseText(r.Title), URL: r.URL, Snippet: collapseText(r.Content)})
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("Tavily 无结果")
	}
	return results, nil
}

// --- 文本化 ---

// FormatSearchResults 结果文本化（回喂模型）：编号列表，标题/链接/摘要各
// 一行；无结果给明确文案，让模型能向用户解释而不是干等。
func FormatSearchResults(query string, results []SearchResult) string {
	if len(results) == 0 {
		return fmt.Sprintf("搜索「%s」没有返回结果。", query)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "搜索「%s」的结果：\n", query)
	for i, r := range results {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, r.Title)
		if r.URL != "" {
			b.WriteString("   链接: " + r.URL + "\n")
		}
		if r.Snippet != "" {
			b.WriteString("   摘要: " + r.Snippet + "\n")
		}
	}
	return b.String()
}

// collapseText 去标签 → 反转义 → 再去一次标签 → 压平空白。第二次剥掉
// 「源码里被实体转义的字面标签」（&lt;b&gt; 反转义后变成 <b>），保证喂给
// 模型的摘要不带任何角括号噪音。
func collapseText(s string) string {
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = reHTMLTag.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}
