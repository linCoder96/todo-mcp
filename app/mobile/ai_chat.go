// ai_chat.go 实现移动端 AI 聊天端点（2026-12-29）：会话 CRUD + SSE 流式发送。
//
// 生成引擎不在本包：移动端与桌面 GUI 同进程，引擎循环（guiweb 的 aiBegin /
// aiGenerate：多轮 function calling，进程内直调 mcp.BuildToolDefs 的同一份
// 工具定义）只装配一份。移动端经 ChatEngine 接口（由 guiweb 注入，与
// SetStaticHandler 同模式）启动/取消生成并订阅事件流；本包只做鉴权后
// （routes 的 auth 包裹）的 JSON 编解码、store 转发与 SSE 帧写出。
//
// 红线：禁止 import app/guiweb（依赖方向倒置）；本包只依赖 app/store 与标准库。
package mobile

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"todo-mcp/app/store"
)

// ChatEvent 是一次生成事件：Name 与桌面 ai:* 事件同名（ai:delta / ai:tool /
// ai:done / ai:error / ai:status / ai:reasoning），Payload 为事件负载。
type ChatEvent struct {
	Name    string
	Payload map[string]any
}

// ChatEngine 是移动端聊天对生成引擎的依赖注入点（guiweb 实现并注入）。
// 生成与 HTTP 连接解耦：连接断开只收口本次 SSE，不取消后台生成（与桌面
// 关闭聊天面板同语义），已产生的消息均已落库，下次打开会话可见。
type ChatEngine interface {
	// Send 追加一条 user 消息并立刻启动一次生成（异步）。返回落库的 user
	// 消息；会话已有生成在进行、模型未配置、消息为空时返回 error。
	Send(sessionID, text string) (*store.AIMessage, error)
	// Cancel 取消指定会话的生成（无生成时空操作）。
	Cancel(sessionID string)
	// Subscribe 订阅生成事件流，返回事件 channel 与取消订阅函数（幂等）。
	// 订阅者积压时引擎侧丢弃事件而非阻塞生成——终态可由 messages 端点补全。
	Subscribe() (<-chan ChatEvent, func())
}

// aiSendMaxBody 发送请求体上限（文本消息远小于此，1 MiB 足够宽裕）。
const aiSendMaxBody = 1 << 20

// aiSessionRoutes 分发 /api/ai/sessions[/{id}[/{action}]]。
func (s *Server) aiSessionRoutes(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) == 0 {
		switch r.Method {
		case http.MethodGet:
			s.aiListSessions(w, r)
		case http.MethodPost:
			s.aiCreateSession(w, r)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
		return
	}
	id := parts[0]
	switch {
	case len(parts) == 1 && r.Method == http.MethodDelete:
		s.aiDeleteSession(w, r, id)
	case len(parts) == 2 && parts[1] == "messages" && r.Method == http.MethodGet:
		s.aiListMessages(w, r, id)
	case len(parts) == 2 && parts[1] == "send" && r.Method == http.MethodPost:
		s.aiSend(w, r, id)
	case len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost:
		s.aiCancel(w, r, id)
	default:
		writeErr(w, http.StatusNotFound, "未找到该接口")
	}
}

// aiListSessions GET /api/ai/sessions：全部会话，最近活跃在前。
func (s *Server) aiListSessions(w http.ResponseWriter, _ *http.Request) {
	sessions, err := s.repo.ListSessions()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

// aiCreateSession POST /api/ai/sessions：新建会话（标题可空）。
func (s *Server) aiCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if r.Body != nil {
		// 空请求体合法（标题可空），解码失败才报错。
		if err := json.NewDecoder(io.LimitReader(r.Body, aiSendMaxBody)).Decode(&body); err != nil && err != io.EOF {
			writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
			return
		}
	}
	session, err := s.repo.CreateSession(body.Title)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": session})
}

// aiListMessages GET /api/ai/sessions/{id}/messages：会话内全部消息（时间正序）。
func (s *Server) aiListMessages(w http.ResponseWriter, _ *http.Request, sessionID string) {
	msgs, err := s.repo.ListMessages(sessionID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

// aiDeleteSession DELETE /api/ai/sessions/{id}：先取消该会话生成，再级联删除。
func (s *Server) aiDeleteSession(w http.ResponseWriter, _ *http.Request, sessionID string) {
	if s.chatEngine != nil {
		s.chatEngine.Cancel(sessionID)
	}
	if err := s.repo.DeleteSession(sessionID); err != nil {
		writeRepoErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// aiCancel POST /api/ai/sessions/{id}/cancel：取消该会话的生成（幂等）。
func (s *Server) aiCancel(w http.ResponseWriter, _ *http.Request, sessionID string) {
	if s.chatEngine == nil {
		writeErr(w, http.StatusNotImplemented, "聊天功能未装配（仅桌面 GUI 模式可用）")
		return
	}
	s.chatEngine.Cancel(sessionID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// aiSend POST /api/ai/sessions/{id}/send：发送消息并以 SSE 流式回传生成事件。
//
// 先订阅再发送：生成可能立刻产出增量，订阅晚于 Send 会丢首批事件。事件
// 按 sessionId 过滤（订阅是全局的，桌面侧板与移动端共用同一引擎）。收到
// 本会话的 ai:done / ai:error 即收口；连接断开只结束本连接，不取消生成。
func (s *Server) aiSend(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.chatEngine == nil {
		writeErr(w, http.StatusNotImplemented, "聊天功能未装配（仅桌面 GUI 模式可用）")
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, aiSendMaxBody)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效: "+err.Error())
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前连接不支持流式响应")
		return
	}

	events, unsubscribe := s.chatEngine.Subscribe()
	defer unsubscribe()

	if _, err := s.chatEngine.Send(sessionID, body.Text); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // 反代不缓冲，保证增量实时到达
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, open := <-events:
			if !open {
				return
			}
			if sessionIDOf(ev.Payload) != sessionID {
				continue
			}
			if !writeSSE(w, flusher, ev) {
				return
			}
			if ev.Name == "ai:done" || ev.Name == "ai:error" {
				return
			}
		}
	}
}

// sessionIDOf 取事件负载里的会话 id（事件无 sessionId 时返回空串，不会误
// 匹配到任何会话）。
func sessionIDOf(payload map[string]any) string {
	id, _ := payload["sessionId"].(string)
	return id
}

// writeSSE 写一帧 SSE 事件；返回 false 表示连接已不可写（调用方收口）。
// 单帧负载序列化失败只跳过该帧，不终止整条流。
func writeSSE(w http.ResponseWriter, flusher http.Flusher, ev ChatEvent) bool {
	data, err := json.Marshal(ev.Payload)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, data); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

