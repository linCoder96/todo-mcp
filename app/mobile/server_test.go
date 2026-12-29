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
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"todo-mcp/app/store"
)

// TestMain 让整个测试进程只绑回环（127.0.0.1）：测试走回环连接，且不让测试
// 二进制触发 Windows 防火墙弹窗——每次 go test 都编译到新的随机临时目录，
// 绑全接口会被防火墙当新程序反复拦；正式运行由 NewServer 绑全接口，不受影响。
func TestMain(m *testing.M) {
	os.Setenv("TODOMCP_MOBILE_BIND", "127.0.0.1")
	os.Exit(m.Run())
}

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

// TestCreateTaskDueAt 锁定创建请求的键名口径（2026-12-29）：TaskInput 无 json
// tag，`due_at` 下划线键匹配不到 DueAt 字段会被静默丢弃——移动端语音确认创建
// 的截止时间曾因此丢失，改走 Go 字段名 `DueAt`（epoch 毫秒）后必须有值。
func TestCreateTaskDueAt(t *testing.T) {
	srv, token := newTestServer(t)
	due := int64(1790000000000)
	resp, data := httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token, map[string]any{
		"title": "带截止时间", "DueAt": due,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("新建应 201，实际 %d body=%s", resp.StatusCode, data)
	}
	var created store.Task
	if err := json.Unmarshal(data, &created); err != nil {
		t.Fatalf("解析新建: %v", err)
	}
	if created.DueAt == nil || *created.DueAt != due {
		t.Fatalf("DueAt 应为 %d，得 %+v", due, created.DueAt)
	}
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

// TestStartWithResumesTokenAndPort 验证配对持久化的复用路径：给定令牌与端口
// 启动后原样生效；重启（新 Server 同参数）得到相同端口与令牌——URL 稳定。
func TestStartWithResumesTokenAndPort(t *testing.T) {
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	repo := store.NewTaskRepo(db)

	const token = "0123456789abcdef0123456789abcdef"
	srv1 := NewServer(repo)
	info1, err := srv1.StartWith(token, 0)
	if err != nil {
		t.Fatalf("StartWith 失败: %v", err)
	}
	if info1.Token != token {
		t.Fatalf("给定令牌应原样使用: %q", info1.Token)
	}
	if info1.Port <= 0 {
		t.Fatalf("Info.Port 应为实际端口，实际 %d", info1.Port)
	}
	if !strings.Contains(srv1.Addr(), ":"+strconv.Itoa(info1.Port)) {
		t.Fatalf("Addr 应与 Port 一致: addr=%s port=%d", srv1.Addr(), info1.Port)
	}
	if err := srv1.Close(); err != nil {
		t.Fatalf("关停失败: %v", err)
	}

	// 重启：同令牌同端口，URL 复用（配对持久化的核心承诺）
	srv2 := NewServer(repo)
	info2, err := srv2.StartWith(token, info1.Port)
	if err != nil {
		t.Fatalf("重启失败: %v", err)
	}
	defer srv2.Close()
	if info2.Token != token || info2.Port != info1.Port {
		t.Fatalf("重启应复用配对: got token=%q port=%d want token=%q port=%d",
			info2.Token, info2.Port, token, info1.Port)
	}
}

// TestStartWithOccupiedPortFallsBack 验证端口被占回退：固定端口被其它监听者
// 占住时静默改用随机端口，令牌不丢（调用方按 Info.Port 回写持久化）。
func TestStartWithOccupiedPortFallsBack(t *testing.T) {
	srv, token := newTestServer(t)
	occupied := srv.Port()

	other := NewServer(srv.repo)
	info, err := other.StartWith(token, occupied)
	if err != nil {
		t.Fatalf("被占端口应回退而非失败: %v", err)
	}
	defer other.Close()
	if info.Port == occupied {
		t.Fatalf("应回退到随机端口，实际仍用 %d", info.Port)
	}
	if info.Token != token {
		t.Fatalf("回退后令牌应保留: %q", info.Token)
	}
}

// TestStartWithEmptyTokenGenerates 验证空令牌（首启）走新生成路径。
func TestStartWithEmptyTokenGenerates(t *testing.T) {
	db, err := store.OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	srv := NewServer(store.NewTaskRepo(db))
	info, err := srv.StartWith("  ", 0)
	if err != nil {
		t.Fatalf("StartWith 失败: %v", err)
	}
	defer srv.Close()
	if len(info.Token) != 2*tokenBytes {
		t.Fatalf("空令牌应新生成 %d hex 字符，实际 %q", 2*tokenBytes, info.Token)
	}
}

// TestRegenerateToken 验证设置页「重新生成令牌」：换令牌、端口沿用、
// 旧令牌立即失效（401）、新令牌可用（200）。
func TestRegenerateToken(t *testing.T) {
	srv, oldToken := newTestServer(t)
	oldPort := srv.Port()

	info, err := srv.Regenerate()
	if err != nil {
		t.Fatalf("Regenerate 失败: %v", err)
	}
	if info.Token == oldToken {
		t.Fatalf("令牌应已更换")
	}
	if info.Port != oldPort {
		t.Fatalf("端口应沿用 %d，实际 %d", oldPort, info.Port)
	}

	// 旧令牌 401
	resp, _ := httpDo(t, "GET", apiURL(srv, oldToken, "/api/tasks"), oldToken, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("旧令牌应 401，实际 %d", resp.StatusCode)
	}
	// 新令牌 200
	resp, _ = httpDo(t, "GET", apiURL(srv, info.Token, "/api/tasks"), info.Token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("新令牌应 200，实际 %d", resp.StatusCode)
	}
}

// TestMobileCreateTaskParentIDPassthrough（2026-12-11 评审修复）：/api/tasks
// 新建认协议口径的下划线键 parent_id——此前 TaskInput 无 json tag，Go 解码
// 匹配不到下划线键，会被静默丢弃建成顶层任务（且挂不存在的父不报错）。
func TestMobileCreateTaskParentIDPassthrough(t *testing.T) {
	srv, token := newTestServer(t)

	parent, err := srv.repo.Create(store.TaskInput{Title: "移动端父任务"})
	if err != nil {
		t.Fatal(err)
	}

	// 下划线键 parent_id 归一生效：201 且 parent_id 落库
	resp, data := httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token,
		map[string]any{"title": "移动端子任务", "parent_id": parent.ID})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("挂父新建应 201，实际 %d body=%s", resp.StatusCode, data)
	}
	var created store.Task
	if err := json.Unmarshal(data, &created); err != nil {
		t.Fatalf("解析新建: %v", err)
	}
	if created.ParentID == nil || *created.ParentID != parent.ID {
		t.Fatalf("parent_id 应落库为 %s，得到 %v", parent.ID, created.ParentID)
	}

	// 归一后校验真生效：挂不存在的父应 400（而非静默建成顶层）
	resp, _ = httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token,
		map[string]any{"title": "孤儿", "parent_id": "0nope"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("挂不存在父应 400，实际 %d body=%s", resp.StatusCode, data)
	}
}

// TestRemoveTaskEndpoint DELETE /api/tasks/{id}：物理删除（含级联子任务），
// 删除后列表不含；不存在 id 返回 404。与桌面删除同一入口。
func TestRemoveTaskEndpoint(t *testing.T) {
	srv, token := newTestServer(t)

	// 建父 + 子
	_, data := httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token, map[string]any{"title": "父"})
	var parent store.Task
	if err := json.Unmarshal(data, &parent); err != nil || parent.ID == "" {
		t.Fatalf("建父失败: %v %s", err, data)
	}
	resp, data := httpDo(t, "POST", apiURL(srv, token, "/api/tasks"), token,
		map[string]any{"title": "子", "parent_id": parent.ID})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("建子应 201，实际 %d body=%s", resp.StatusCode, data)
	}

	// 删除父（级联子）
	resp, data = httpDo(t, http.MethodDelete, apiURL(srv, token, "/api/tasks/"+parent.ID), token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("删除应 200，实际 %d body=%s", resp.StatusCode, data)
	}
	var deleted store.Task
	if err := json.Unmarshal(data, &deleted); err != nil || deleted.ID != parent.ID {
		t.Fatalf("删除结果异常: %v %s", err, data)
	}

	// 列表应不含父（子已级联删）
	_, data = httpDo(t, "GET", apiURL(srv, token, "/api/tasks"), token, nil)
	var list struct {
		Tasks []*store.Task `json:"tasks"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("解析清单: %v", err)
	}
	if len(list.Tasks) != 0 {
		t.Fatalf("删除后应无任务（含级联子），实际 %d", len(list.Tasks))
	}

	// 不存在 id → 404
	resp, _ = httpDo(t, http.MethodDelete, apiURL(srv, token, "/api/tasks/0nope"), token, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("删不存在应 404，实际 %d", resp.StatusCode)
	}
}
