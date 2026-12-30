// tool_permissions / ai_tool_audit（GUI 内置 AI 工具权限闸门，v23）读写测试：
// 临时库验证回路，不碰真实数据。
package store

import (
	"path/filepath"
	"testing"
)

func newPermTestRepo(t *testing.T) *TaskRepo {
	t.Helper()
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewTaskRepo(db)
}

func TestToolPermissionOverrideRoundTrip(t *testing.T) {
	repo := newPermTestRepo(t)

	// 无覆盖行 = 空 map（全部走代码默认策略）
	overrides, err := repo.ToolPermissionOverrides()
	if err != nil || len(overrides) != 0 {
		t.Fatalf("空库应无覆盖: %v %+v", err, overrides)
	}

	// 保存 + 读回
	if err := repo.SaveToolPermission("run_command", PolicyAllow); err != nil {
		t.Fatalf("保存覆盖失败: %v", err)
	}
	if err := repo.SaveToolPermission("create_task", PolicyDeny); err != nil {
		t.Fatalf("保存覆盖失败: %v", err)
	}
	overrides, err = repo.ToolPermissionOverrides()
	if err != nil || len(overrides) != 2 ||
		overrides["run_command"] != PolicyAllow || overrides["create_task"] != PolicyDeny {
		t.Fatalf("读回不一致: %v %+v", err, overrides)
	}

	// UPSERT：同名覆盖更新而非新增
	if err := repo.SaveToolPermission("run_command", PolicyDeny); err != nil {
		t.Fatalf("覆盖更新失败: %v", err)
	}
	overrides, _ = repo.ToolPermissionOverrides()
	if len(overrides) != 2 || overrides["run_command"] != PolicyDeny {
		t.Fatalf("UPSERT 后应仍 2 行且值更新: %+v", overrides)
	}

	// 非法策略在应用层拒绝
	if err := repo.SaveToolPermission("create_task", "yes"); err == nil {
		t.Fatal("非法策略应报错")
	}

	// 重置回默认：行删除且幂等
	if err := repo.ResetToolPermission("run_command"); err != nil {
		t.Fatalf("重置失败: %v", err)
	}
	if err := repo.ResetToolPermission("run_command"); err != nil {
		t.Fatalf("重复重置应幂等: %v", err)
	}
	overrides, _ = repo.ToolPermissionOverrides()
	if len(overrides) != 1 || overrides["create_task"] != PolicyDeny {
		t.Fatalf("重置后应只剩 create_task 覆盖: %+v", overrides)
	}
}

func TestAppendToolAuditAndList(t *testing.T) {
	repo := newPermTestRepo(t)

	yes, no := true, false
	e1, err := repo.AppendToolAudit(ToolAuditEntry{
		SessionID: "s1", Tool: "list_tasks", Source: AuditSourceGui,
		Policy: PolicyAllow, Decision: DecisionAllowed, OK: &yes, ArgsHash: "abc123",
	})
	if err != nil {
		t.Fatalf("写入审计失败: %v", err)
	}
	if _, err := repo.AppendToolAudit(ToolAuditEntry{
		SessionID: "s1", Tool: "remove_task", Source: AuditSourceMobile,
		Policy: PolicyDeny, Decision: DecisionBlocked, OK: nil, ArgsHash: "def456",
	}); err != nil {
		t.Fatalf("写入拒绝审计失败: %v", err)
	}
	if _, err := repo.AppendToolAudit(ToolAuditEntry{
		SessionID: "s2", Tool: "create_task", Source: AuditSourceGui,
		Policy: PolicyConfirm, Decision: DecisionApproved, OK: &no, ArgsHash: "",
	}); err != nil {
		t.Fatalf("写入批准审计失败: %v", err)
	}

	list, err := repo.ListToolAudit(10)
	if err != nil || len(list) != 3 {
		t.Fatalf("应读回 3 条: %v %+v", err, list)
	}
	// 最近在前（同毫秒按 id 字典序倒序）
	if list[0].ID == e1.ID {
		t.Fatalf("首条应为最近写入: %+v", list[0])
	}
	last := list[len(list)-1]
	if last.ID != e1.ID || last.Tool != "list_tasks" || last.Decision != DecisionAllowed ||
		last.OK == nil || !*last.OK || last.ArgsHash != "abc123" || last.CreatedAt <= 0 {
		t.Fatalf("最早一条内容不对: %+v", last)
	}
	// ok=NULL 的拒绝记录
	var blocked *ToolAudit
	for _, a := range list {
		if a.Decision == DecisionBlocked {
			blocked = a
		}
	}
	if blocked == nil || blocked.OK != nil || blocked.Source != AuditSourceMobile {
		t.Fatalf("拒绝记录应 ok=NULL 且入口 mobile: %+v", blocked)
	}

	// limit 生效
	if list, err = repo.ListToolAudit(2); err != nil || len(list) != 2 {
		t.Fatalf("limit=2 应只回 2 条: %v %+v", err, list)
	}
}

func TestAppendToolAuditValidation(t *testing.T) {
	repo := newPermTestRepo(t)
	yes := true
	cases := []struct {
		name string
		e    ToolAuditEntry
	}{
		{"缺会话", ToolAuditEntry{Tool: "t", Source: AuditSourceGui, Policy: PolicyAllow, Decision: DecisionAllowed}},
		{"缺工具", ToolAuditEntry{SessionID: "s", Source: AuditSourceGui, Policy: PolicyAllow, Decision: DecisionAllowed}},
		{"非法入口", ToolAuditEntry{SessionID: "s", Tool: "t", Source: "stdio", Policy: PolicyAllow, Decision: DecisionAllowed}},
		{"非法策略", ToolAuditEntry{SessionID: "s", Tool: "t", Source: AuditSourceGui, Policy: "maybe", Decision: DecisionAllowed}},
		{"非法决策", ToolAuditEntry{SessionID: "s", Tool: "t", Source: AuditSourceGui, Policy: PolicyAllow, Decision: "perhaps", OK: &yes}},
	}
	for _, c := range cases {
		if _, err := repo.AppendToolAudit(c.e); err == nil {
			t.Fatalf("%s 应报错", c.name)
		}
	}
}

// TestMigrateV23PermissionTables：v22 存量库升级后两张新表立即可用。
func TestMigrateV23PermissionTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "todo.db")
	buildDBAt(t, path, 22)

	db, err := OpenAt(path)
	if err != nil {
		t.Fatalf("从 v22 打开失败: %v", err)
	}
	defer db.Close()
	if got := userVersion(t, db); got != latestVersion {
		t.Fatalf("应升到 v%d，得到 v%d", latestVersion, got)
	}
	repo := NewTaskRepo(db)
	if err := repo.SaveToolPermission("run_command", PolicyDeny); err != nil {
		t.Fatalf("升级后写权限覆盖失败: %v", err)
	}
	yes := true
	if _, err := repo.AppendToolAudit(ToolAuditEntry{
		SessionID: "s", Tool: "run_command", Source: AuditSourceGui,
		Policy: PolicyDeny, Decision: DecisionBlocked, OK: &yes,
	}); err != nil {
		t.Fatalf("升级后写审计失败: %v", err)
	}
}
