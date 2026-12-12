// 搜索后端测试：Bing 结果页解析（纯函数）+ 两家后端的 HTTP 行为（httptest
// 假端点）+ 构造器与结果文本化。零真实网络。
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeBingPage 覆盖解析器要点：实体转义、内层标签、&包装跳转链接、
// 无标题残块。
const fakeBingPage = `<!doctype html><html><body><ol id="b_results">
<li class="b_algo"><h2><a class="b_topTitle" href="https://wails.io/docs/v3">Wails v3 文档</a></h2>
<div class="b_caption"><p class="b_lineclamp4">Wails v3 是 Go 桌面框架，支持 &lt;b&gt;多窗口&lt;/b&gt; 与 WebKit。</p></div></li>
<li class="b_algo"><h2><a href="https://example.com/post?x=1&amp;y=2">Wails v3 发布说明</a></h2><p class="b_lineclamp">v3.0.0 Beta 已发布。</p></li>
<li class="b_algo"><h2><a href="/ck/a?sl=1&amp;u=a1aHR0cDovL3JlYWwuc2l0ZS5jb20v">被包装的链接</a></h2><p>应解出真实地址。</p></li>
<li class="b_algo"><div>没有标题的残块</div></li>
</ol></body></html>`

func TestParseBingResults(t *testing.T) {
	results := parseBingResults(fakeBingPage)
	if len(results) != 3 {
		t.Fatalf("应解析出 3 条（无标题残块跳过）: %+v", results)
	}
	first := results[0]
	if first.Title != "Wails v3 文档" || first.URL != "https://wails.io/docs/v3" {
		t.Fatalf("第一条不对: %+v", first)
	}
	if !strings.Contains(first.Snippet, "多窗口") || strings.Contains(first.Snippet, "<") {
		t.Fatalf("摘要应去实体保留文本: %q", first.Snippet)
	}
	if results[1].URL != "https://example.com/post?x=1&y=2" {
		t.Fatalf("URL 实体应反转义: %q", results[1].URL)
	}
	if results[2].URL != "http://real.site.com/" {
		t.Fatalf("跳转链接应解出真实地址: %q", results[2].URL)
	}
	if results[2].Title != "被包装的链接" {
		t.Fatalf("包装链接块的标题应保留: %+v", results[2])
	}
}

func TestParseBingResultsEdgeCases(t *testing.T) {
	for name, page := range map[string]string{
		"空页":     "<html></html>",
		"无结果块":   `<div class="b_no">没有找到</div>`,
		"垃圾内容":   "not html at all",
		"h2 无锚点": `<li class="b_algo"><h2><span>no anchor</span></h2></li>`,
	} {
		if got := parseBingResults(page); len(got) != 0 {
			t.Fatalf("%s 应解析为空，实际 %+v", name, got)
		}
	}
}

func TestUnwrapBingLink(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://direct.example.com/a?b=1", "https://direct.example.com/a?b=1"},
		{"/ck/a?u=a1aHR0cDovL3JlYWwuc2l0ZS5jb20v", "http://real.site.com/"},
		{"/ck/a?u=nonsense", "/ck/a?u=nonsense"},               // 无 a1 前缀原样
		{"/ck/a?u=a1!!!bad-base64", "/ck/a?u=a1!!!bad-base64"}, // 解码失败原样
	}
	for _, tc := range cases {
		if got := unwrapBingLink(tc.in); got != tc.want {
			t.Fatalf("unwrap(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClampCount(t *testing.T) {
	if clampCount(0) != 5 || clampCount(-3) != 5 {
		t.Fatalf("非正数应给默认 5")
	}
	if clampCount(3) != 3 || clampCount(99) != 10 {
		t.Fatalf("钳制范围 [1,10] 不对")
	}
}

func TestBingSearchHTTP(t *testing.T) {
	var gotQuery, gotCount, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotQuery, gotCount, gotUA = q.Get("q"), q.Get("count"), r.Header.Get("User-Agent")
		fmt.Fprint(w, fakeBingPage)
	}))
	defer srv.Close()

	oldBase := bingSearchBase
	bingSearchBase = srv.URL
	defer func() { bingSearchBase = oldBase }()

	sp, err := NewSearchProvider("bing", "")
	if err != nil || sp == nil {
		t.Fatalf("构造 bing 后端失败: %v", err)
	}
	results, err := sp.Search(context.Background(), "wails v3", 2)
	if err != nil {
		t.Fatalf("搜索失败: %v", err)
	}
	if gotQuery != "wails v3" || gotCount != "2" {
		t.Fatalf("请求参数不对: q=%q count=%q", gotQuery, gotCount)
	}
	if gotUA == "" || !strings.Contains(gotUA, "Mozilla") {
		t.Fatalf("应带浏览器 UA: %q", gotUA)
	}
	// 页面里有 3 条可解析结果，count=2 只回 2 条
	if len(results) != 2 {
		t.Fatalf("应按 count 截断为 2 条: %+v", results)
	}
}

func TestBingSearchFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden) // 模拟被反爬拦截
	}))
	defer srv.Close()
	oldBase := bingSearchBase
	bingSearchBase = srv.URL
	defer func() { bingSearchBase = oldBase }()

	sp, _ := NewSearchProvider("bing", "")
	if _, err := sp.Search(context.Background(), "x", 5); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("非 200 应报错: %v", err)
	}
	if _, err := sp.Search(context.Background(), "  ", 5); err == nil {
		t.Fatalf("空搜索词应报错")
	}
}

func TestTavilySearchHTTP(t *testing.T) {
	var gotAuth, gotCT string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		fmt.Fprint(w, `{"results":[{"title":"Result <b>One</b>","url":"https://a.example.com","content":"内容一"},{"title":"","url":"https://b.example.com","content":"内容二"}]}`)
	}))
	defer srv.Close()

	oldBase := tavilySearchBase
	tavilySearchBase = srv.URL
	defer func() { tavilySearchBase = oldBase }()

	sp, err := NewSearchProvider("tavily", "tvly-test-key")
	if err != nil || sp == nil {
		t.Fatalf("构造 tavily 后端失败: %v", err)
	}
	results, err := sp.Search(context.Background(), "golang sse", 3)
	if err != nil {
		t.Fatalf("搜索失败: %v", err)
	}
	if gotAuth != "Bearer tvly-test-key" {
		t.Fatalf("应带 Bearer key: %q", gotAuth)
	}
	if !strings.Contains(gotCT, "application/json") {
		t.Fatalf("应为 JSON 请求: %q", gotCT)
	}
	if gotBody["query"] != "golang sse" || gotBody["max_results"] != float64(3) {
		t.Fatalf("请求体不对: %+v", gotBody)
	}
	if len(results) != 2 || results[0].Title != "Result One" || results[0].URL != "https://a.example.com" || results[0].Snippet != "内容一" {
		t.Fatalf("结果解析不对: %+v", results)
	}
}

func TestTavilySearchFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[]}`)
	}))
	defer srv.Close()
	sp := newTavilySearch(srv.URL, "tvly-accidental")
	if _, err := sp.Search(context.Background(), "x", 5); err == nil {
		t.Fatalf("空结果应报错")
	}
	if _, err := NewSearchProvider("tavily", "  "); err == nil {
		t.Fatalf("tavily 缺 key 构造应报错")
	}
	if _, err := NewSearchProvider("google", ""); err == nil || !strings.Contains(err.Error(), "未知搜索源") {
		t.Fatalf("未知源构造应报错: %v", err)
	}
	if sp, err := NewSearchProvider("", ""); sp != nil || err != nil {
		t.Fatalf("未配置应返回 nil 不报错: %v %+v", err, sp)
	}
}

func TestFormatSearchResults(t *testing.T) {
	out := FormatSearchResults("wails", []SearchResult{
		{Title: "标题一", URL: "https://a.example.com", Snippet: "摘要一"},
		{Title: "标题二"},
	})
	for _, want := range []string{"搜索「wails」的结果", "1. 标题一", "https://a.example.com", "摘要一", "2. 标题二"} {
		if !strings.Contains(out, want) {
			t.Fatalf("输出缺 %q: %q", want, out)
		}
	}
	if out := FormatSearchResults("wails", nil); !strings.Contains(out, "没有返回结果") {
		t.Fatalf("空结果应有明确文案: %q", out)
	}
}
