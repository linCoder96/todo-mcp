package guiweb

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"todo-mcp/app/store"
)

// AC1：未配置模型时到点不建会话，只报 schedule:error，且标记触发（不重复弹错）。
func TestFireDueOnceTasksWithoutAIConfig(t *testing.T) {
	svc, repo := newTestService(t)
	now := time.Now().UnixMilli()
	task, err := repo.Create(store.TaskInput{Title: "到点执行", RunAt: new(now - 1000)})
	if err != nil {
		t.Fatal(err)
	}
	type event struct {
		name string
		data map[string]any
	}
	events := make([]event, 0)
	fireDueOnceTasks(repo, svc, now, func(name string, data map[string]any) {
		events = append(events, event{name, data})
	})
	if len(events) != 1 || events[0].name != "schedule:error" {
		t.Fatalf("事件 = %+v, want 1 个 schedule:error", events)
	}
	if events[0].data["taskId"] != task.ID {
		t.Fatalf("事件 taskId = %v", events[0].data["taskId"])
	}
	if got := mustTask(t, repo, task.ID).RunFiredAt; got == nil {
		t.Fatal("未配置模型也应标记已触发，避免每轮重试")
	}
	// 第二轮不再产生事件
	fireDueOnceTasks(repo, svc, now, func(name string, data map[string]any) {
		events = append(events, event{name, data})
	})
	if len(events) != 1 {
		t.Fatalf("重复触发产生事件: %+v", events)
	}
}

// AC2：已配置模型时到点建专用 AI 会话并投递指令（schedule:fire + 会话落库）。
// 用本地 500 端点让生成快速失败，不访问真实模型；此处只验调起链路。
func TestFireDueOnceTasksLaunchesAISession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()
	svc, repo := newTestService(t)
	if err := repo.SaveAIConfig(&store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "test-model",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	task, err := repo.Create(store.TaskInput{Title: "晨间处理", RunAt: new(now - 1000)})
	if err != nil {
		t.Fatal(err)
	}
	var fired map[string]any
	fireDueOnceTasks(repo, svc, now, func(name string, data map[string]any) {
		if name == "schedule:fire" {
			fired = data
		}
	})
	if fired == nil || fired["taskId"] != task.ID {
		t.Fatalf("未发出 schedule:fire: %+v", fired)
	}
	sid, _ := fired["sessionId"].(string)
	if sid == "" {
		t.Fatal("schedule:fire 缺 sessionId")
	}
	sessions, err := repo.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sessions {
		if s.ID == sid {
			found = true
		}
	}
	if !found {
		t.Fatalf("AI 会话未落库: %s", sid)
	}
	msgs, err := repo.ListMessages(sid)
	if err != nil || len(msgs) == 0 || msgs[0].Content != scheduledPrompt(task) {
		t.Fatalf("会话首条指令不符: %+v, err=%v", msgs, err)
	}
}

// AC3：投递给 AI 的指令必须点名任务标题与描述，并要求用工具执行、记录动态。
func TestScheduledPrompt(t *testing.T) {
	desc := "检查今日待办并写结论"
	prompt := scheduledPrompt(&store.Task{Title: "晨间处理", Description: &desc})
	for _, want := range []string{"晨间处理", desc, "工具", "动态"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("指令缺少 %q: %s", want, prompt)
		}
	}
	if got := scheduledPrompt(&store.Task{Title: "无描述任务"}); strings.Contains(got, "描述：") {
		t.Fatalf("无描述不应拼出「描述：」: %s", got)
	}
}

func mustTask(t *testing.T, repo *store.TaskRepo, id string) *store.Task {
	t.Helper()
	task, err := repo.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return task
}
