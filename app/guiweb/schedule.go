// 单次定时执行（2026-12-22）：tasks.run_at 到点后调起 AI 助手会话执行任务。
//
// 调度器每 scheduleInterval 扫一次到期任务，先原子抢占 run_fired_at
// （防重启/轮询重复触发），再建专用 AI 会话并推 schedule:fire 事件让前端
// 打开该会话，最后调 AISend 启动既有的 agent 工具循环（与手动对话同源，
// ai:delta / ai:tool / ai:done 事件照常推前端）。
package guiweb

import (
	"fmt"
	"log"
	"strings"
	"time"

	"todo-mcp/app/store"
)

const scheduleInterval = 10 * time.Second

// scheduleLoop GUI 常驻轮询（不依赖托盘开关：进程活着就能到点执行）。
func scheduleLoop(repo *store.TaskRepo, svc *TaskService, stop <-chan struct{}, emit func(event string, payload map[string]any)) {
	ticker := time.NewTicker(scheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		fireDueOnceTasks(repo, svc, time.Now().UnixMilli(), emit)
	}
}

// fireDueOnceTasks 取到期任务并逐条抢占触发；AISend 失败/模型未配置时仍保留
// run_fired_at，配合 schedule:error 通知用户，避免每 10 秒重复弹错。
func fireDueOnceTasks(repo *store.TaskRepo, svc *TaskService, now int64, emit func(event string, payload map[string]any)) {
	tasks, err := repo.DueOnceTasks(now)
	if err != nil {
		log.Printf("单次定时扫描失败: %v", err)
		return
	}
	for _, task := range tasks {
		ok, err := repo.MarkRunFired(task.ID, now)
		if err != nil {
			log.Printf("单次定时抢占失败 | task=%s | err=%v", task.ID, err)
			continue
		}
		if !ok {
			continue
		}
		// 抢占即写 updated_at；广播让 GUI 列表立刻看到「已执行」，
		// 不必等 2 秒 data_version 探测。
		svc.changed()
		fireScheduledTask(repo, svc, task, emit)
	}
}

// fireScheduledTask 建专用 AI 会话并投递执行指令。
func fireScheduledTask(repo *store.TaskRepo, svc *TaskService, task *store.Task, emit func(event string, payload map[string]any)) {
	cfg, err := repo.LoadAIConfig()
	if err != nil || !cfg.Ready() {
		emitSchedule(emit, "schedule:error", map[string]any{
			"taskId": task.ID, "title": task.Title, "error": "尚未配置可用的 AI 模型，单次定时未能执行",
		})
		return
	}
	session, err := repo.CreateSession("定时任务：" + task.Title)
	if err != nil {
		emitSchedule(emit, "schedule:error", map[string]any{
			"taskId": task.ID, "title": task.Title, "error": fmt.Sprintf("创建 AI 会话失败: %v", err),
		})
		return
	}
	emitSchedule(emit, "schedule:fire", map[string]any{
		"taskId": task.ID, "sessionId": session.ID, "title": task.Title,
	})
	if _, err := svc.AISend(session.ID, scheduledPrompt(task), nil); err != nil {
		emitSchedule(emit, "schedule:error", map[string]any{
			"taskId": task.ID, "sessionId": session.ID, "title": task.Title, "error": err.Error(),
		})
	}
}

// scheduledPrompt 到点投递给 AI 的指令：点名任务 + 要求用工具执行并记动态。
func scheduledPrompt(task *store.Task) string {
	desc := ""
	if task.Description != nil && strings.TrimSpace(*task.Description) != "" {
		desc = "；描述：" + strings.TrimSpace(*task.Description)
	}
	return fmt.Sprintf("定时任务到点，请执行任务「%s」%s。先查看该任务详情与动态，按任务要求使用可用工具完成相应操作；如无需额外操作，简述结论即可。完成后在任务动态里记录执行结果，并用简体中文简要汇报。", task.Title, desc)
}

func emitSchedule(emit func(string, map[string]any), event string, payload map[string]any) {
	if emit != nil {
		emit(event, payload)
	}
}
