// Provider 接口与共享的 HTTP/SSE 基建。三个协议适配器只负责报文互转，
// 连接、状态码检查、SSE 事件切分都在这里统一处理。
package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Provider 是协议适配器的统一接口。
type Provider interface {
	// Protocol 返回协议标识（openai / anthropic / gemini，诊断日志用）。
	Protocol() string
	// StreamChat 发起一次流式对话：onDelta 在收到增量时同步回调（同一条
	// goroutine，回调返回 error 即中止）；返回聚合后的完整 assistant 消息
	// 与 finish 原因（Finish* 常量）。网络/协议错误以中文 error 返回。
	StreamChat(ctx context.Context, req ChatRequest, onDelta func(StreamDelta) error) (Message, string, error)
}

// httpClient 不设总超时：流式响应的读取时长由 ctx 取消控制（用户点停止、
// 会话切换、GUI 退出都会取消），全局超时会误杀长回答。
var httpClient = &http.Client{}

// postSSE 发起流式 POST：非 200 时把响应体里的 error.message 解出来报错
// （三家协议的错误体同构），200 时返回响应供 SSE 扫描（调用方负责 Close）。
func postSSE(ctx context.Context, url string, headers map[string]string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("连接模型端点失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, endpointError(resp.StatusCode, resp.Body)
	}
	return resp, nil
}

// endpointError 从错误响应体提取人类可读的信息：优先解析
// {"error":{"message":"..."}}（OpenAI/Anthropic/Gemini 同构），退回原文摘录。
func endpointError(status int, body io.Reader) error {
	excerpt, _ := io.ReadAll(io.LimitReader(body, 4096))
	var wire struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if err := json.Unmarshal(excerpt, &wire); err == nil {
		msg = strings.TrimSpace(wire.Error.Message)
	}
	if msg == "" {
		msg = strings.TrimSpace(string(excerpt))
	}
	if msg == "" {
		return fmt.Errorf("模型端点返回 HTTP %d", status)
	}
	return fmt.Errorf("模型端点返回 HTTP %d: %s", status, msg)
}

// sseEvent 是一条 SSE 事件（event 名对 OpenAI/Gemini 为空，Anthropic 用它
// 区分事件类型；data 为负载，多行 data 按规范以 \n 连接）。
type sseEvent struct {
	Event string
	Data  string
}

// scanSSE 按 SSE 规范切分流（空行分发事件、冒号行是注释心跳、event/data
// 头收集字段），每条事件同步调用 handle；handle 返回 error 立即中止。
// 连接在无结尾空行的情况下关闭时，EOF 前累积的事件也会补发。
func scanSSE(r io.Reader, handle func(sseEvent) error) error {
	br := bufio.NewReader(r)
	var event string
	var data []string
	flush := func() error {
		if event == "" && len(data) == 0 {
			return nil
		}
		ev := sseEvent{Event: event, Data: strings.Join(data, "\n")}
		event, data = "", nil
		return handle(ev)
	}
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if err := flush(); err != nil {
					return err
				}
			case strings.HasPrefix(line, ":"):
				// 注释/心跳行
			case strings.HasPrefix(line, "event:"):
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if err != nil {
			if err == io.EOF {
				return flush()
			}
			return fmt.Errorf("读取流式响应失败: %w", err)
		}
	}
}

// decodeJSONData 解析一条 data 负载为 JSON（把「data: 不是 JSON」归为协议
// 错误而不是静默吞掉）。
func decodeJSONData(ev sseEvent, out any) error {
	if err := json.Unmarshal([]byte(ev.Data), out); err != nil {
		return fmt.Errorf("流式响应 data 不是合法 JSON: %w", err)
	}
	return nil
}

// toolCallBuilder 按 Index 聚合流式分片的工具调用（OpenAI 原生按 index
// 分片，Gemini 由适配器自增序号喂进来）。取结果时按 Index 升序输出。
type toolCallBuilder struct {
	order []int
	calls map[int]*ToolCall
}

func (b *toolCallBuilder) start(index int, id, name string) {
	if _, ok := b.calls[index]; ok {
		return
	}
	if b.calls == nil {
		b.calls = map[int]*ToolCall{}
	}
	b.order = append(b.order, index)
	b.calls[index] = &ToolCall{ID: id, Name: name}
}

func (b *toolCallBuilder) appendArgs(index int, fragment string) {
	call, ok := b.calls[index]
	if !ok {
		return
	}
	call.Arguments += fragment
}

// result 按 Index 升序返回聚合结果（空参数补 "{}"，模型偶尔省略）。
func (b *toolCallBuilder) result() []ToolCall {
	out := make([]ToolCall, 0, len(b.order))
	for _, i := range b.order {
		call := b.calls[i]
		if call.Arguments == "" {
			call.Arguments = "{}"
		}
		out = append(out, *call)
	}
	return out
}
