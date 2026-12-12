// 技能 bindings 与引擎注入测试：临时目录 + 临时库（newTestService），不碰真实数据。
package guiweb

import (
	"os"
	"path/filepath"
	"strings"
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

	// 非法名拒绝（路径穿越 / 非存在文件 / 非 .md）
	for _, bad := range []string{"../escape.md", "sub\\x.md", "不存在.md", "说明.txt"} {
		if err := svc.AISkillToggle(bad, true); err == nil {
			t.Fatalf("非法名应拒绝: %q", bad)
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
	if _, err := svc.AISend(sess.ID, "聊聊汇报风格"); err != nil {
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
