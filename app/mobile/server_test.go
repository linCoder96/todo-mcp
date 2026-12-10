// app/mobile 包的读写回路测试：起临时库 + 真实 HTTP 服务，验证：
// 鉴权（无令牌 401）、清单/单条、新建/更新/状态切换、动态、统计、字段、
// 附件路径。遵循 guiweb/service_test.go 的临时库模式（store.OpenAt），
// 不触碰真实数据。
package mobile

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"todo-mcp/app/store"
)

// newTestServer 起临时库 + 局域网服务（自动端口），返回 server 与 token。
func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.NewTaskRepo(db)
	srv := NewServer(repo)
	info, err := srv.Start()
	if err != nil {
		t.Fatalf("启动移动端服务失败: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, info.Token
}

// httpDo 带令牌请求；令牌空则模拟匿名访问。
func httpDo(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

// apiURL 组装带 token 的 API URL。
func apiURL(srv *Server, token, path string) string {
	return "http://" + srv.Addr() + path + "?token=" + token
}

func TestAuthRequired(t *testing.T) {
	srv, _ := newTestServer(t)
	// 无令牌 → 401
	resp, _ := httpDo(t, "GET", "http://"+srv.Addr()+"/api/tasks", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("匿名访问应 401，实际 %d", resp.StatusCode)
	}
	// 错误令牌 → 401
	resp, _ = httpDo(t, "GET", "http://"+srv.Addr()+"/api/tasks", "deadbeef", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误令牌应 401，实际 %d", resp.StatusCode)
	}
}

func TestTaskCRUDRoundTrip(t *testing.T) {
	srv, token := newTestServer(t)

	// 空清单
	resp, data := httpDo(t, "GET", apiURL(srv, token, "/api/tasks"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("清单应 200，实际 %d", resp.StatusCode)
	}
	var list struct {
		Tasks []*store.Task `json:"tasks"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("解析清单: %v", err)
	}
	if len(list.Tasks) != 0 {
		t.Fatalf("初始应无任务，实际 %d", len(list.Tasks))
	}

	// 新建
	create := map[string]any{"title": "移动端任务", "priority": 2}
	resp, data = httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token, create)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("新建应 201，实际 %d body=%s", resp.StatusCode, data)
	}
	var created store.Task
	if err := json.Unmarshal(data, &created); err != nil {
		t.Fatalf("解析新建: %v", err)
	}
	if created.ID == "" || created.Title != "移动端任务" {
		t.Fatalf("新建结果异常: %+v", created)
	}

	// 更新标题
	patch := map[string]any{"title": "改过的标题"}
	resp, data = httpDo(t, "PATCH", apiURL(srv, token, "/api/tasks/"+created.ID), token, patch)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("更新应 200，实际 %d", resp.StatusCode)
	}
	var updated store.Task
	_ = json.Unmarshal(data, &updated)
	if updated.Title != "改过的标题" {
		t.Fatalf("更新标题失败: %+v", updated)
	}

	// 状态切换：开始 → 完成
	resp, data = httpDo(t, "POST", apiURL(srv, token, "/api/tasks/"+created.ID+"/start"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("开始应 200，实际 %d", resp.StatusCode)
	}
	var started store.Task
	_ = json.Unmarshal(data, &started)
	if started.Status != 1 {
		t.Fatalf("开始后状态应为 1，实际 %d", started.Status)
	}

	resp, data = httpDo(t, "POST", apiURL(srv, token, "/api/tasks/"+created.ID+"/complete"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("完成应 200，实际 %d", resp.StatusCode)
	}
	var done store.Task
	_ = json.Unmarshal(data, &done)
	if done.Status != 2 {
		t.Fatalf("完成后状态应为 2，实际 %d", done.Status)
	}

	// 动态
	comment := map[string]any{"body": "移动端动态"}
	resp, data = httpDo(t, "POST", apiURL(srv, token, "/api/tasks/"+created.ID+"/comments"), token, comment)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("加动态应 201，实际 %d body=%s", resp.StatusCode, data)
	}

	// 单条详情应含动态
	resp, data = httpDo(t, "GET", apiURL(srv, token, "/api/tasks/"+created.ID), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("详情应 200，实际 %d", resp.StatusCode)
	}
	var detail struct {
		Task     *store.Task          `json:"task"`
		Comments []*store.TaskComment `json:"comments"`
	}
	if err := json.Unmarshal(data, &detail); err != nil {
		t.Fatalf("解析详情: %v", err)
	}
	if detail.Task == nil || len(detail.Comments) != 1 || detail.Comments[0].Body != "移动端动态" {
		t.Fatalf("详情异常: task=%v comments=%+v", detail.Task, detail.Comments)
	}

	// 统计
	resp, data = httpDo(t, "GET", apiURL(srv, token, "/api/stats"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("统计应 200，实际 %d", resp.StatusCode)
	}
	if !strings.Contains(string(data), `"Total":1`) && !strings.Contains(string(data), `"total":1`) {
		t.Fatalf("统计应含 Total=1: %s", data)
	}
}

func TestFieldListAndNotFound(t *testing.T) {
	srv, token := newTestServer(t)

	// 字段列表
	resp, data := httpDo(t, "GET", apiURL(srv, token, "/api/fields"), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("字段应 200，实际 %d", resp.StatusCode)
	}
	if !strings.Contains(string(data), "fields") {
		t.Fatalf("字段响应异常: %s", data)
	}

	// 不存在的任务 → 404
	resp, _ = httpDo(t, "GET", apiURL(srv, token, "/api/tasks/nonexistent"), token, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在任务应 404，实际 %d", resp.StatusCode)
	}
}
