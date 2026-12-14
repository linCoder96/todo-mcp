// ai_sessions / ai_messages（多轮对话持久化）读写测试：临时库验证回路，不碰真实数据。
package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newAIChatRepo(t *testing.T) *TaskRepo {
	t.Helper()
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewTaskRepo(db)
}

func TestAISessionLifecycle(t *testing.T) {
	repo := newAIChatRepo(t)

	// 空白标题落「新会话」，超长截断
	s1, err := repo.CreateSession("  ")
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	if s1.Title != "新会话" || s1.ID == "" || s1.CreatedAt <= 0 {
		t.Fatalf("默认标题/字段异常: %+v", s1)
	}
	long := strings.Repeat("长", 300)
	s2, err := repo.CreateSession(long)
	if err != nil {
		t.Fatalf("创建长标题会话失败: %v", err)
	}
	if len(s2.Title) != maxAISessionTitleLen {
		t.Fatalf("长标题应截断到 %d，实际 %d", maxAISessionTitleLen, len(s2.Title))
	}

	// 追加消息刷新 updated_at → 列表倒序把 s1 顶到最前。
	// updated_at 是 UnixMilli：CI 慢机上「建 s2」与「追加」可能落进同一毫秒，
	// 打平后 ORDER BY 退化为 created_at DESC（s2 反超）——先隔 5ms 保证严格递增。
	time.Sleep(5 * time.Millisecond)
	if _, err := repo.AppendMessage(s1.ID, AIMessageInput{Role: AIRoleUser, Content: "帮我看看今天有什么任务"}); err != nil {
		t.Fatalf("追加 user 消息失败: %v", err)
	}
	sessions, err := repo.ListSessions()
	if err != nil {
		t.Fatalf("查询会话列表失败: %v", err)
	}
	if len(sessions) != 2 || sessions[0].ID != s1.ID {
		t.Fatalf("列表应按最近活跃倒序: %+v", sessions)
	}

	// 重命名只改标题，不动 updated_at（不把会话顶到最前）
	if err := repo.RenameSession(s1.ID, "今日盘点"); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	sessions, _ = repo.ListSessions()
	if sessions[0].ID != s1.ID || sessions[0].Title != "今日盘点" {
		t.Fatalf("重命名后异常: %+v", sessions[0])
	}
	if err := repo.RenameSession("不存在", "x"); err == nil {
		t.Fatalf("重命名不存在的会话应报错")
	}
}

func TestAIMessageRoundTrip(t *testing.T) {
	repo := newAIChatRepo(t)
	s, err := repo.CreateSession("")
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	u, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleUser, Content: "把高优先级任务列出来"})
	if err != nil {
		t.Fatalf("追加 user 消息失败: %v", err)
	}
	a, err := repo.AppendMessage(s.ID, AIMessageInput{
		Role: AIRoleAssistant, Content: "",
		ToolCallsJSON: `[{"id":"call_1","name":"list_tasks","arguments":"{\"filter\":[{\"field\":\"priority\",\"op\":\"eq\",\"value\":3}]}"}]`,
	})
	if err != nil {
		t.Fatalf("追加 assistant 消息失败: %v", err)
	}
	r, err := repo.AppendMessage(s.ID, AIMessageInput{
		Role: AIRoleTool, Content: `{"tasks":[{"id":"t1","title":"发版"}]}`,
		ToolCallID: "call_1", ToolName: "list_tasks",
	})
	if err != nil {
		t.Fatalf("追加 tool 消息失败: %v", err)
	}
	final, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleAssistant, Content: "高优先级有 1 条：发版"})
	if err != nil {
		t.Fatalf("追加最终回复失败: %v", err)
	}

	msgs, err := repo.ListMessages(s.ID)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("应读回 4 条消息，实际 %d", len(msgs))
	}
	if msgs[0].ID != u.ID || msgs[0].Role != AIRoleUser || msgs[0].Content != u.Content {
		t.Fatalf("第 1 条不一致: %+v", msgs[0])
	}
	if msgs[1].ID != a.ID || msgs[1].ToolCallsJSON == "" {
		t.Fatalf("assistant 的 tool_calls_json 未读回: %+v", msgs[1])
	}
	if msgs[2].ID != r.ID || msgs[2].ToolCallID != "call_1" || msgs[2].ToolName != "list_tasks" {
		t.Fatalf("tool 消息关联字段未读回: %+v", msgs[2])
	}
	if msgs[3].ID != final.ID || msgs[3].ToolCallID != "" || msgs[3].ToolCallsJSON != "" {
		t.Fatalf("普通消息不应带工具字段: %+v", msgs[3])
	}

	// 空会话返回空切片（nil）
	empty, err := repo.ListMessages("无此会话")
	if err != nil {
		t.Fatalf("查询空会话消息失败: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("空会话应返回空切片: %+v", empty)
	}
}

// TestAIMessageDurationRoundTrip：v13 的 duration_ms 语义——非 nil 落库读回，
// nil（user 消息/存量）保持 nil（区分「无耗时」与「0 毫秒」）。
func TestAIMessageDurationRoundTrip(t *testing.T) {
	repo := newAIChatRepo(t)
	s, _ := repo.CreateSession("")

	// user 消息不记耗时
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleUser, Content: "hi"}); err != nil {
		t.Fatalf("追加 user 消息失败: %v", err)
	}
	// assistant 带耗时（含 0 毫秒——必须与 nil 区分）
	zero := int64(0)
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleAssistant, Content: "a", DurationMs: &zero}); err != nil {
		t.Fatalf("追加 assistant 消息失败: %v", err)
	}
	// tool 带耗时
	tool := int64(1234)
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{
		Role: AIRoleTool, Content: "{}", ToolCallID: "c1", ToolName: "list_tasks", DurationMs: &tool,
	}); err != nil {
		t.Fatalf("追加 tool 消息失败: %v", err)
	}

	msgs, err := repo.ListMessages(s.ID)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("应 3 条消息，实际 %d", len(msgs))
	}
	if msgs[0].DurationMs != nil {
		t.Fatalf("user 消息耗时应为 nil，得到 %d", *msgs[0].DurationMs)
	}
	if msgs[1].DurationMs == nil || *msgs[1].DurationMs != 0 {
		t.Fatalf("assistant 耗时应读回 0（非 nil），得到 %+v", msgs[1].DurationMs)
	}
	if msgs[2].DurationMs == nil || *msgs[2].DurationMs != 1234 {
		t.Fatalf("tool 耗时应读回 1234，得到 %+v", msgs[2].DurationMs)
	}
}

func TestAIMessageValidationAndCascade(t *testing.T) {
	repo := newAIChatRepo(t)
	s, _ := repo.CreateSession("")

	// 角色枚举 / tool 消息必带关联字段 / 非法 tool_calls_json / 内容超长
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{Role: "system"}); err == nil {
		t.Fatalf("非法角色应报错")
	}
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleTool, Content: "x"}); err == nil {
		t.Fatalf("tool 消息缺调用 id 应报错")
	}
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{
		Role: AIRoleAssistant, ToolCallsJSON: "{bad",
	}); err == nil {
		t.Fatalf("非法 tool_calls_json 应报错")
	}
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{
		Role: AIRoleUser, Content: strings.Repeat("长", maxAIMessageContentLen+1),
	}); err == nil {
		t.Fatalf("超长内容应报错")
	}
	if _, err := repo.AppendMessage("不存在的会话", AIMessageInput{Role: AIRoleUser}); err == nil {
		t.Fatalf("向不存在会话追加应报错")
	}

	// 校验失败不落任何行
	msgs, _ := repo.ListMessages(s.ID)
	if len(msgs) != 0 {
		t.Fatalf("校验失败不应落行: %+v", msgs)
	}

	// 删除会话级联删消息；重复删除报错
	if _, err := repo.AppendMessage(s.ID, AIMessageInput{Role: AIRoleUser, Content: "hi"}); err != nil {
		t.Fatalf("追加消息失败: %v", err)
	}
	if err := repo.DeleteSession(s.ID); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
	msgs, _ = repo.ListMessages(s.ID)
	if len(msgs) != 0 {
		t.Fatalf("级联删除失败，还剩 %d 条", len(msgs))
	}
	if err := repo.DeleteSession(s.ID); err == nil {
		t.Fatalf("重复删除应报错")
	}
}
