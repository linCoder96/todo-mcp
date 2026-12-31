// 技能 bindings 与引擎注入测试：临时目录 + 临时库（newTestService），不碰真实数据。
package guiweb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"todo-mcp/app/ai"
	"todo-mcp/app/store"
)

func TestAISkillsBindings(t *testing.T) {
	svc, _ := newTestService(t)
	svc.skillsDir = t.TempDir()

	// 空目录 = 空清单（不算错）
	res, err := svc.AISkills()
	if err != nil || res.Dir != svc.skillsDir || len(res.Skills) != 0 {
		t.Fatalf("空目录应返回空清单: %+v %v", res, err)
	}

	// 落两个技能文件（文件名排序：数据.md < 周报.md）
	for name, content := range map[string]string{
		"数据.md":  "查询前先想清楚口径",
		"周报.md":  "汇报只给结论和风险",
		"说明.txt": "不是技能",
	} {
		if err := os.WriteFile(filepath.Join(svc.skillsDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("写技能文件失败: %v", err)
		}
	}
	res, err = svc.AISkills()
	if err != nil || len(res.Skills) != 2 {
		t.Fatalf("应列出 2 个技能: %+v %v", res, err)
	}
	// 文件名字节序排序：周(0xE5) < 数(0xE6)
	if res.Skills[0].Name != "周报.md" || res.Skills[0].Title != "周报" || !res.Skills[0].Enabled || res.Skills[0].Preview == "" {
		t.Fatalf("技能条目字段不对: %+v", res.Skills[0])
	}

	// 关掉周报.md → 清单变禁用态；再开回来
	if err := svc.AISkillToggle("周报.md", false); err != nil {
		t.Fatalf("关闭技能失败: %v", err)
	}
	res, _ = svc.AISkills()
	if res.Skills[0].Enabled {
		t.Fatalf("周报.md 应为禁用态: %+v", res.Skills[0])
	}
	if !res.Skills[1].Enabled {
		t.Fatalf("数据.md 不应被波及: %+v", res.Skills[1])
	}
	if err := svc.AISkillToggle("周报.md", true); err != nil {
		t.Fatalf("开启技能失败: %v", err)
	}
	res, _ = svc.AISkills()
	if !res.Skills[0].Enabled {
		t.Fatalf("周报.md 应恢复启用: %+v", res.Skills[0])
	}

	// 非法名拒绝（路径穿越 / 非存在 / 非技能 / 伪装键）
	for _, bad := range []string{"../escape.md", "sub\\x.md", "不存在.md", "说明.txt", "sub.md"} {
		if err := svc.AISkillToggle(bad, true); err == nil {
			t.Fatalf("非法名应拒绝: %q", bad)
		}
	}

	// 目录技能包：<dir>/<包名>/SKILL.md 也进清单、可用目录名开关
	pkg := filepath.Join(svc.skillsDir, "herdr-workflow")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatalf("建技能包失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "SKILL.md"), []byte("---\nname: herdr-workflow\ndescription: 干活\n---\n正文"), 0o644); err != nil {
		t.Fatalf("写 SKILL.md 失败: %v", err)
	}
	res, _ = svc.AISkills()
	var found bool
	for _, sk := range res.Skills {
		if sk.Name == "herdr-workflow" {
			found = true
			if sk.Title != "herdr-workflow" || sk.Preview != "干活" || !sk.Enabled {
				t.Fatalf("目录技能包条目不对: %+v", sk)
			}
		}
	}
	if !found {
		t.Fatalf("目录技能包应进清单: %+v", res.Skills)
	}
	if err := svc.AISkillToggle("herdr-workflow", false); err != nil {
		t.Fatalf("按目录名关闭技能包失败: %v", err)
	}
	res, _ = svc.AISkills()
	for _, sk := range res.Skills {
		if sk.Name == "herdr-workflow" && sk.Enabled {
			t.Fatalf("目录技能包应为禁用态: %+v", sk)
		}
	}

	// 技能功能不可用（skillsDir 空）：清单为空、开关报错
	svc.skillsDir = ""
	if res, err := svc.AISkills(); err != nil || res.Dir != "" || len(res.Skills) != 0 {
		t.Fatalf("未注入目录应返回空结果: %+v %v", res, err)
	}
	if err := svc.AISkillToggle("a.md", true); err == nil {
		t.Fatalf("未注入目录时开关应报错")
	}
}

// TestAIEngineSkillsInjected 配置技能目录后，启用技能注入 system、禁用技能
// 不注入；每回合现读目录（改文件下次发送即生效）。
func TestAIEngineSkillsInjected(t *testing.T) {
	svc, _ := newTestService(t)
	dir := t.TempDir()
	svc.skillsDir = dir
	files := map[string]string{
		"周报风格.md":         "汇报只给结论和风险",
		"关掉的.md":          "不该注入的内容",
		ai.SkillsFileName: `{"disabled":["关掉的.md"]}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("写文件失败: %v", err)
		}
	}

	var bodies []map[string]any
	srv := scriptedOpenAI(t, []func(body map[string]any) []string{
		func(body map[string]any) []string {
			bodies = append(bodies, body)
			return []string{textChunk("收到")}
		},
	})
	defer srv.Close()

	_, done, failed := aiCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "聊聊汇报风格", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case <-done:
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(10 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}

	sys := bodies[0]["messages"].([]any)[0].(map[string]any)["content"].(string)
	if !strings.Contains(sys, "用户技能") || !strings.Contains(sys, "汇报只给结论和风险") {
		t.Fatalf("system 应注入启用技能: %q", sys)
	}
	if strings.Contains(sys, "不该注入的内容") {
		t.Fatalf("禁用技能不应注入: %q", sys)
	}
}

// TestAIAgentRunCommand 端到端：开关开启 → run_command 进工具清单 → 模型
// 调用（echo 中文验证 GBK 解码归一）→ 结果文本化回喂（命令本体+退出码+输出）。
// 命令不碰任务库，不广播 tasks:changed。
func TestAIAgentRunCommand(t *testing.T) {
	var bodies []map[string]any
	srv := scriptedOpenAI(t, []func(body map[string]any) []string{
		func(body map[string]any) []string { // 第 1 轮：模型要执行命令
			bodies = append(bodies, body)
			return []string{toolCallChunk("call_1", "run_command", `{"command":"echo 引擎命令探针"}`)}
		},
		func(body map[string]any) []string { // 第 2 轮：拿到输出总结
			bodies = append(bodies, body)
			return []string{textChunk("命令跑完了")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	var mu sync.Mutex
	notifyCount := 0
	svc.notify = func() { mu.Lock(); notifyCount++; mu.Unlock() }
	_, done, failed := aiCaptureEvents(t)

	sess, _ := svc.AINewSession("")
	// run_command 默认允许（2026-12-31）：本测试验证命令工具本体，设置页开关开启
	// 即走循环；显式覆盖为 allow 保持与默认一致（覆盖路径无害）。
	if err := svc.SaveToolPermission("run_command", store.PolicyAllow); err != nil {
		t.Fatalf("放开 run_command 权限失败: %v", err)
	}
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
		RunCommandEnabled: true,
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "跑个命令试试", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case payload := <-done:
		if payload["cancelled"] == true {
			t.Fatalf("不应被取消: %+v", payload)
		}
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(15 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}

	toolsJSON, _ := json.Marshal(bodies[0]["tools"])
	if !strings.Contains(string(toolsJSON), `"run_command"`) {
		t.Fatalf("第 1 轮请求应声明 run_command 工具: %s", toolsJSON)
	}
	sysMsg := bodies[0]["messages"].([]any)[0].(map[string]any)
	if !strings.Contains(sysMsg["content"].(string), "执行本机命令") {
		t.Fatalf("system 应含命令使用说明: %+v", sysMsg)
	}

	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if msgs[2].Role != store.AIRoleTool || msgs[2].ToolName != "run_command" || msgs[2].ToolCallID != "call_1" {
		t.Fatalf("tool 消息关联不对: %+v", msgs[2])
	}
	for _, want := range []string{"命令: echo 引擎命令探针", "退出码 0", "引擎命令探针"} {
		if !strings.Contains(msgs[2].Content, want) {
			t.Fatalf("命令回喂缺 %q: %s", want, msgs[2].Content)
		}
	}
	if msgs[2].DurationMs == nil {
		t.Fatalf("tool 消息应带执行耗时: %+v", msgs[2])
	}
	mu.Lock()
	defer mu.Unlock()
	if notifyCount != 0 {
		t.Fatalf("run_command 不应广播 tasks:changed: %d", notifyCount)
	}
}

// TestAIRunCommandDisabled 开关关闭时：工具不进清单，硬调被权限闸门拦截
// （run_command 默认 deny，2026-12-30 权限闸门先行于工具执行）。
func TestAIRunCommandDisabled(t *testing.T) {
	srv := scriptedOpenAI(t, []func(map[string]any) []string{
		func(map[string]any) []string {
			return []string{toolCallChunk("call_1", "run_command", `{"command":"echo x"}`)}
		},
		func(map[string]any) []string {
			return []string{textChunk("命令能力未开启")}
		},
	})
	defer srv.Close()

	svc, repo := newTestService(t)
	_, done, failed := aiCaptureEvents(t)
	sess, _ := svc.AINewSession("")
	if _, err := svc.AISaveConfig(store.AIConfig{
		Protocol: store.AIProtocolOpenAI, BaseURL: srv.URL, Model: "m",
		RunCommandEnabled: false,
	}); err != nil {
		t.Fatalf("存配置失败: %v", err)
	}
	if _, err := svc.AISend(sess.ID, "跑个命令", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	select {
	case <-done:
	case p := <-failed:
		t.Fatalf("生成报错: %+v", p)
	case <-time.After(15 * time.Second):
		t.Fatalf("等待 ai:done 超时")
	}
	msgs, err := repo.ListMessages(sess.ID)
	if err != nil || len(msgs) != 4 {
		t.Fatalf("应有 4 条消息: %v %+v", err, msgs)
	}
	if msgs[2].ToolName != "run_command" || !strings.Contains(msgs[2].Content, "开关未开启") {
		t.Fatalf("关闭时硬调应被能力开关禁止回喂: %+v content=%s", msgs[2], msgs[2].Content)
	}
}
