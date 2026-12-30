// mobile_chat.go 实现 mobile.ChatEngine：把移动端 AI 聊天接到桌面同一份
// agent 引擎（aiBegin / aiGenerate：多轮 function calling，进程内直调
// mcp.BuildToolDefs 的同一份工具定义）。
//
// 依赖方向：guiweb → mobile（与 mobile.go 同方向）；mobile 侧只定义接口，
// 绝不 import guiweb。移动端聊天因此与桌面聊天面板完全同源——同一份工具
// 定义、同一套事件口径（ai:delta / ai:tool / ai:done / ai:error / ai:status /
// ai:reasoning），桌面与手机同时打开同一会话时看到同一场生成。
package guiweb

import (
	"todo-mcp/app/mobile"
	"todo-mcp/app/store"
)

// mobileChatEngine 实现 mobile.ChatEngine。
type mobileChatEngine struct {
	svc *TaskService
}

// Send 追加一条 user 消息并启动生成。移动端只发文本（附件后续迭代），语义
// 与桌面 AISend 完全一致：会话已有生成时报冲突、模型未配置时提示去设置页。
func (e *mobileChatEngine) Send(sessionID, text string) (*store.AIMessage, error) {
	// 移动端入口：与桌面同一引擎同一闸门，审计口径区分来源（source=mobile）
	return e.svc.aiSend(sessionID, text, nil, store.AuditSourceMobile)
}

// Cancel 取消指定会话的生成（与桌面「停止生成」同一入口）。
func (e *mobileChatEngine) Cancel(sessionID string) {
	e.svc.AICancelSession(sessionID)
}

// Subscribe 订阅生成事件流（桌面窗口仍走 aiEvents，两路互不影响）。
func (e *mobileChatEngine) Subscribe() (<-chan mobile.ChatEvent, func()) {
	return aiSubscribe()
}
