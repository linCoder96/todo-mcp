// REST API 与静态资源路由（app/mobile 包）。
//
// 只做 store 的只读/写转发，零语义重实现；写操作沿用 store 层三态补丁。
// 移动端只实现基础功能，故 API 面收敛为：清单/单条/新建/更新/状态切换/
// 动态/字段/统计/附件回放/语音 AI 提取（/ai-extract，核心在 app/ai）。
// 全部请求须带访问令牌（Bearer 或 ?token=）。
package mobile

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"todo-mcp/app/store"
)

// routes 装配路由：静态移动端入口 + /api/* + /attachment/*。
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", s.auth(s.api))
	mux.HandleFunc("/attachment/", s.auth(s.attachment))
	mux.HandleFunc("/", s.static)
	return mux
}

// auth 校验访问令牌；静态页不鉴权（本身无数据，脚本从 URL 读 token）。
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validToken(r) {
			writeErr(w, http.StatusUnauthorized, "缺少或错误的访问令牌")
			return
		}
		next(w, r)
	}
}

// validToken 从 Authorization 头或查询参数取令牌，常量时间比较。
func (s *Server) validToken(r *http.Request) bool {
	provided := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		provided = strings.TrimPrefix(h, "Bearer ")
	}
	if provided == "" {
		provided = r.URL.Query().Get("token")
	}
	if provided == "" || s.token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

// api 分发 /api/*。
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api")
	switch {
	case path == "/tasks" && r.Method == http.MethodGet:
		s.listTasks(w, r)
	case path == "/tasks" && r.Method == http.MethodPost:
		s.createTask(w, r)
	case path == "/stats" && r.Method == http.MethodGet:
		s.stats(w, r)
	case path == "/fields" && r.Method == http.MethodGet:
		s.listFields(w, r)
	case path == "/ai-extract" && r.Method == http.MethodPost:
		s.aiExtract(w, r)
	default:
		// 子路径：/tasks/{id}、/tasks/{id}/{action}、/tasks/{id}/comments
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) >= 2 && parts[0] == "ai" && parts[1] == "sessions" {
			s.aiSessionRoutes(w, r, parts[2:])
			return
		}
		if len(parts) >= 2 && parts[0] == "tasks" {
			id := parts[1]
			switch {
			case len(parts) == 2 && r.Method == http.MethodGet:
				s.getTask(w, r, id)
			case len(parts) == 2 && r.Method == http.MethodPatch:
				s.updateTask(w, r, id)
			case len(parts) == 2 && r.Method == http.MethodDelete:
				s.removeTask(w, r, id)
			case len(parts) == 3 && parts[2] == "comments" && r.Method == http.MethodPost:
				s.addComment(w, r, id)
			case len(parts) == 3 && r.Method == http.MethodPost:
				s.taskAction(w, r, id, parts[2])
			default:
				writeErr(w, http.StatusNotFound, "未找到该接口")
			}
			return
		}
		writeErr(w, http.StatusNotFound, "未找到该接口")
	}
}

// attachment 流式回放附件（图片内联 / 文件下载），复用 store 路径推导。
func (s *Server) attachment(w http.ResponseWriter, r *http.Request) {
	// /attachment/<kind>/<taskID>/<storedName>
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 4 {
		http.NotFound(w, r)
		return
	}
	kind, taskID, storedName := parts[1], parts[2], parts[3]
	if storedName == "" || strings.Contains(storedName, "..") || strings.Contains(storedName, "/") {
		http.NotFound(w, r)
		return
	}
	var path string
	var err error
	if kind == "image" {
		path, err = s.repo.ImagePath(taskID, storedName)
	} else if kind == "file" {
		path, err = s.repo.FilePath(taskID, storedName)
	} else {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(filepath.Ext(storedName))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	if kind == "file" {
		w.Header().Set("Content-Disposition", "attachment")
	}
	http.ServeFile(w, r, path)
}

// static 提供静态资源：全部委托给注入的处理器（guiweb 的移动端处理器会把
// /、/mobile、/mobile/ 路由到 mobile.html，其余路径透传嵌入 FS 服务
// /assets/*——页面引用的 JS/CSS 必须从这里出去，否则手机端白屏）。
// 未注入（独立测试场景）时根路径给出明确提示，其余 404。
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if s.staticHandler != nil {
		s.staticHandler.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/" || r.URL.Path == "/mobile" || r.URL.Path == "/mobile/" {
		writeErr(w, http.StatusNotFound, "移动端页面未配置")
		return
	}
	http.NotFound(w, r)
}

// ---------- API 实现 ----------

// listTasks GET /api/tasks：未归档全量清单（移动端列表页用）。
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.repo.List(store.TaskFilter{}, store.RowCeiling, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

// getTask GET /api/tasks/{id}：单条详情（含自定义值/图片/文件/动态）。
func (s *Server) getTask(w http.ResponseWriter, r *http.Request, id string) {
	task, err := s.repo.Get(id)
	if err != nil {
		writeRepoErr(w, err)
		return
	}
	comments, cerr := s.repo.Comments(id)
	if cerr != nil {
		writeErr(w, http.StatusInternalServerError, cerr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task, "comments": comments})
}

// createTask POST /api/tasks：新建（标题/描述/优先级/到期/开始日期/自定义值）。
// parent_id 键名归一（2026-12-11 评审修复）：TaskInput 无 json tag，Go 解码
// 大小写不敏感但匹配不到下划线键，协议口径的 "parent_id" 会被静默丢弃——
// body 缓冲后双解码，显式归一到 ParentID。
func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	var in store.TaskInput
	if err := json.Unmarshal(body, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	var alias struct {
		ParentID *string `json:"parent_id"`
	}
	if err := json.Unmarshal(body, &alias); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	if alias.ParentID != nil {
		in.ParentID = alias.ParentID
	}
	if strings.TrimSpace(in.Title) == "" {
		writeErr(w, http.StatusBadRequest, "标题不能为空")
		return
	}
	task, err := s.repo.Create(in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

// removeTask DELETE /api/tasks/{id}：物理删除 + 级联子任务/评论/附件/字段值
// （store.Remove 语义）。与桌面删除同一入口；移动端 UI 侧负责两连击防误删。
func (s *Server) removeTask(w http.ResponseWriter, _ *http.Request, id string) {
	task, err := s.repo.Remove(id)
	if err != nil {
		writeRepoErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

// updateTask PATCH /api/tasks/{id}：三态补丁（见 store.TaskPatch 语义）。
func (s *Server) updateTask(w http.ResponseWriter, r *http.Request, id string) {
	var patch store.TaskPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	task, err := s.repo.Update(id, patch)
	if err != nil {
		writeRepoErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

// taskAction POST /api/tasks/{id}/{action}：状态切换。
// action: start | complete | reopen | archive | unarchive。
func (s *Server) taskAction(w http.ResponseWriter, r *http.Request, id, action string) {
	var task *store.Task
	var err error
	switch action {
	case "start":
		task, err = s.repo.StartTask(id)
	case "complete":
		task, err = s.repo.Complete(id)
	case "reopen":
		task, err = s.repo.Reopen(id)
	case "archive":
		task, err = s.repo.Archive(id)
	case "unarchive":
		task, err = s.repo.Unarchive(id)
	default:
		writeErr(w, http.StatusNotFound, "未知操作 "+action)
		return
	}
	if err != nil {
		writeRepoErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

// addComment POST /api/tasks/{id}/comments：写动态（GUI 侧作者「我」口径）。
func (s *Server) addComment(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	if _, err := s.repo.AddComment(id, store.CommentSourceGUI, "我", body.Body); err != nil {
		writeRepoErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

// listFields GET /api/fields：自定义字段列表（移动端展示列）。
func (s *Server) listFields(w http.ResponseWriter, _ *http.Request) {
	fields, err := s.repo.ListFields()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fields": fields})
}

// stats GET /api/stats：概览统计。
func (s *Server) stats(w http.ResponseWriter, _ *http.Request) {
	stats, err := s.repo.Stats(time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// ---------- 响应辅助 ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeRepoErr 把 store 错误映射为 HTTP 状态（ErrNotFound → 404，其余 500）。
func writeRepoErr(w http.ResponseWriter, err error) {
	if isNotFound(err) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// 任务删除与 AI 会话删除的「不存在」错误串不同（store 侧权威），都映射 404。
	return strings.Contains(msg, "未找到任务") || strings.Contains(msg, "未找到 AI 会话")
}
