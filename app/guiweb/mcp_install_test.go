package guiweb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// newTestSpec 临时目录里的客户端规格（目录存在 = 已安装）。
func newTestSpec(t *testing.T, shape string) (mcpClientSpec, string) {
	t.Helper()
	dir := t.TempDir()
	return mcpClientSpec{
		ID:        "workbuddy",
		Name:      "WorkBuddy",
		Config:    filepath.Join(dir, "mcp.json"),
		Shape:     shape,
		DetectDir: dir,
	}, dir
}

// readJSONMap 读并解析配置文件为通用对象。
func readJSONMap(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	root := map[string]any{}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("解析 %s 失败: %v\n内容: %s", path, err, raw)
	}
	return root
}

// todoEntry 从配置对象里取 todo-mcp 条目（按形状）。
func todoEntry(t *testing.T, root map[string]any, shape string) map[string]any {
	t.Helper()
	servers, err := mcpServersMap(root, shape, false)
	if err != nil || servers == nil {
		t.Fatalf("定位 servers 失败: %v", err)
	}
	entry, ok := servers[mcpServerName].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 %s 条目: %v", mcpServerName, servers)
	}
	return entry
}

// AC1：配置文件不存在时创建并写入 command/args，不生成备份。
func TestInstallMcpClientCreatesNewConfig(t *testing.T) {
	sp, dir := newTestSpec(t, shapeTopServers)
	exe := filepath.Join(dir, "todo-mcp.exe")
	info, err := installMcpClient(sp, exe)
	if err != nil {
		t.Fatalf("installMcpClient 失败: %v", err)
	}
	if !info.Configured || info.Command != exe {
		t.Fatalf("返回状态不符: %+v", info)
	}
	entry := todoEntry(t, readJSONMap(t, sp.Config), shapeTopServers)
	if entry["command"] != exe {
		t.Fatalf("command = %v, want %s", entry["command"], exe)
	}
	args, _ := entry["args"].([]any)
	if len(args) != 1 || args[0] != mcpServerArg {
		t.Fatalf("args = %v, want [%s]", entry["args"], mcpServerArg)
	}
	if isFile(sp.Config + ".todo-mcp.bak") {
		t.Fatal("首次创建不应生成备份")
	}
}

// AC2：合并写入保留其它 server；重装更新路径且备份只留接入前原样。
func TestInstallMcpClientMergesAndBacksUpOnce(t *testing.T) {
	sp, dir := newTestSpec(t, shapeTopServers)
	orig := `{
  "mcpServers": {
    "magpie": { "type": "http", "url": "http://127.0.0.1:11111/mcp/magpie/hub/workbuddy" }
  }
}
`
	if err := os.WriteFile(sp.Config, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	firstExe := filepath.Join(dir, "old", "todo-mcp.exe")
	if _, err := installMcpClient(sp, firstExe); err != nil {
		t.Fatalf("第一次写入失败: %v", err)
	}
	root := readJSONMap(t, sp.Config)
	servers, _ := mcpServersMap(root, shapeTopServers, false)
	if _, ok := servers["magpie"]; !ok {
		t.Fatal("已有 server 被覆盖丢失")
	}
	bak, err := os.ReadFile(sp.Config + ".todo-mcp.bak")
	if err != nil || string(bak) != orig {
		t.Fatalf("备份内容不符: err=%v 内容=%s", err, bak)
	}

	// 换路径重装：条目更新，备份仍是接入前原样
	newExe := filepath.Join(dir, "new", "todo-mcp.exe")
	if _, err := installMcpClient(sp, newExe); err != nil {
		t.Fatalf("第二次写入失败: %v", err)
	}
	if got := todoEntry(t, readJSONMap(t, sp.Config), shapeTopServers)["command"]; got != newExe {
		t.Fatalf("重装后 command = %v, want %s", got, newExe)
	}
	bak2, _ := os.ReadFile(sp.Config + ".todo-mcp.bak")
	if string(bak2) != orig {
		t.Fatal("备份被覆盖，不再是接入前原样")
	}
}

// AC3：ZCode 形状（mcp.servers + type:stdio），保留同文件里的其它顶层字段。
func TestInstallMcpClientZCodeShape(t *testing.T) {
	sp, dir := newTestSpec(t, shapeMcpServers)
	orig := `{
  "mcp": { "servers": { "other": { "command": "x" } } },
  "plugins": { "enabledPlugins": { "foo": true } }
}`
	if err := os.WriteFile(sp.Config, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "todo-mcp.exe")
	if _, err := installMcpClient(sp, exe); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	root := readJSONMap(t, sp.Config)
	entry := todoEntry(t, root, shapeMcpServers)
	if entry["command"] != exe || entry["type"] != "stdio" {
		t.Fatalf("ZCode 条目不符: %v", entry)
	}
	servers, _ := mcpServersMap(root, shapeMcpServers, false)
	if _, ok := servers["other"]; !ok {
		t.Fatal("已有 mcp.servers 条目丢失")
	}
	plugins, _ := root["plugins"].(map[string]any)
	if plugins == nil {
		t.Fatal("顶层其它字段丢失")
	}
}

// AC4：配置损坏/形状不符时报错且不改动原文件。
func TestInstallMcpClientRejectsBrokenConfig(t *testing.T) {
	cases := map[string]string{
		"非法JSON":   "not json{",
		"servers非对象": `{"mcpServers": ["a"]}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			sp, _ := newTestSpec(t, shapeTopServers)
			if err := os.WriteFile(sp.Config, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := installMcpClient(sp, "D:/x/todo-mcp.exe"); err == nil {
				t.Fatal("应返回错误")
			}
			after, _ := os.ReadFile(sp.Config)
			if string(after) != content {
				t.Fatalf("出错时原文件被改动: %s", after)
			}
		})
	}
}

// AC5：客户端未安装（目录与配置都不存在）时拒绝写入。
func TestInstallMcpClientRequiresInstalled(t *testing.T) {
	base := t.TempDir()
	sp := mcpClientSpec{
		ID:        "workbuddy",
		Name:      "WorkBuddy",
		Config:    filepath.Join(base, "missing", "mcp.json"),
		Shape:     shapeTopServers,
		DetectDir: filepath.Join(base, "missing"),
	}
	if _, err := installMcpClient(sp, "D:/x/todo-mcp.exe"); err == nil {
		t.Fatal("未安装时应返回错误")
	}
	if isFile(sp.Config) {
		t.Fatal("不应创建配置文件")
	}
}

// AC6：探测结果——未接入/已接入/未安装，已安装排在前面。
func TestDetectMcpClients(t *testing.T) {
	home := t.TempDir()
	// WorkBuddy：已安装且已接入
	wbDir := filepath.Join(home, ".workbuddy")
	if err := os.MkdirAll(wbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(home, "todo-mcp.exe")
	if err := os.WriteFile(filepath.Join(wbDir, "mcp.json"),
		[]byte(`{"mcpServers":{"todo-mcp":{"command":"`+filepath.ToSlash(exe)+`","args":["--mcp"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// ZCode：已安装未接入
	if err := os.MkdirAll(filepath.Join(home, ".zcode", "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".zcode", "cli", "config.json"),
		[]byte(`{"mcp":{"servers":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Claude：未安装（无对应目录）
	specs := mcpClientSpecs(home, filepath.Join(home, "appdata"))
	got := detectMcpClients(specs)
	if len(got) != 3 {
		t.Fatalf("客户端数量 = %d, want 3", len(got))
	}
	byID := map[string]McpClientInfo{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if !byID["workbuddy"].Installed || !byID["workbuddy"].Configured {
		t.Fatalf("workbuddy 状态不符: %+v", byID["workbuddy"])
	}
	if !byID["zcode"].Installed || byID["zcode"].Configured {
		t.Fatalf("zcode 状态不符: %+v", byID["zcode"])
	}
	if byID["claude"].Installed {
		t.Fatalf("claude 不应被识别为已安装: %+v", byID["claude"])
	}
	if !got[0].Installed || !got[1].Installed || got[2].Installed {
		t.Fatalf("已安装客户端应排在前面: %+v", got)
	}
}

// AC7：未知客户端 ID 被拒绝。
func TestInstallMcpClientUnknownID(t *testing.T) {
	svc, _ := newTestService(t)
	if _, err := svc.InstallMcpClient("no-such-client"); err == nil {
		t.Fatal("未知客户端应返回错误")
	}
}

// AC8：已有条目 key 叫 todo 且 command 指向旧路径的 todo-mcp.exe 时，
// 原地更新该 key（保留 env 等字段），不追加第二个 todo-mcp 条目。
func TestInstallMcpClientUpdatesExistingKeyByCommand(t *testing.T) {
	sp, dir := newTestSpec(t, shapeMcpServers)
	orig := `{
  "mcp": {
    "servers": {
      "todo": {
        "type": "stdio",
        "command": "D:/project/spaceXXXL/todo-mcp.exe",
        "args": ["--mcp"],
        "env": { "DO_NOT_TRACK": "1" }
      }
    }
  }
}`
	if err := os.WriteFile(sp.Config, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	// 检测侧：任意 key 的 todo-mcp 条目都算已接入
	if cmd, ok := readInstalledCommand(sp); !ok || cmd != "D:/project/spaceXXXL/todo-mcp.exe" {
		t.Fatalf("readInstalledCommand = %q,%v", cmd, ok)
	}
	exe := filepath.Join(dir, "todo-mcp.exe")
	if _, err := installMcpClient(sp, exe); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	root := readJSONMap(t, sp.Config)
	servers, _ := mcpServersMap(root, shapeMcpServers, false)
	if _, ok := servers[mcpServerName]; ok {
		t.Fatalf("不应新增 %s 条目（会重复挂载）: %v", mcpServerName, servers)
	}
	entry, ok := servers["todo"].(map[string]any)
	if !ok {
		t.Fatalf("原 todo 条目丢失: %v", servers)
	}
	if entry["command"] != exe {
		t.Fatalf("command = %v, want %s", entry["command"], exe)
	}
	if env, _ := entry["env"].(map[string]any); env["DO_NOT_TRACK"] != "1" {
		t.Fatalf("env 字段丢失: %v", entry)
	}
}

// AC9：key 叫 todo 但 command 不是 todo-mcp 时，不误判为已接入，正常新增 todo-mcp。
func TestInstallMcpClientIgnoresUnrelatedTodoKey(t *testing.T) {
	sp, dir := newTestSpec(t, shapeMcpServers)
	orig := `{"mcp":{"servers":{"todo":{"type":"stdio","command":"D:/other/todo.exe","args":[]}}}}`
	if err := os.WriteFile(sp.Config, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readInstalledCommand(sp); ok {
		t.Fatal("command 不是 todo-mcp 时不应判定为已接入")
	}
	exe := filepath.Join(dir, "todo-mcp.exe")
	if _, err := installMcpClient(sp, exe); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	servers, _ := mcpServersMap(readJSONMap(t, sp.Config), shapeMcpServers, false)
	if _, ok := servers["todo"]; !ok {
		t.Fatal("无关条目 todo 不应被改动")
	}
	if got := todoEntry(t, readJSONMap(t, sp.Config), shapeMcpServers)["command"]; got != exe {
		t.Fatalf("新增 todo-mcp command = %v, want %s", got, exe)
	}
}

// AC10：TaskService 服务层端到端（USERPROFILE 指到临时 home）：探测 → 写入 → 再探测已接入。
func TestServiceMcpClientsAndInstallEndToEnd(t *testing.T) {
	home := t.TempDir()
	wbDir := filepath.Join(home, ".workbuddy")
	if err := os.MkdirAll(wbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "appdata"))
	svc, _ := newTestService(t)

	var before McpClientInfo
	for _, c := range svc.McpClients() {
		if c.ID == "workbuddy" {
			before = c
		}
	}
	if !before.Installed || before.Configured {
		t.Fatalf("初始状态不符: %+v", before)
	}
	if _, err := svc.InstallMcpClient("workbuddy"); err != nil {
		t.Fatalf("InstallMcpClient 失败: %v", err)
	}
	var after McpClientInfo
	for _, c := range svc.McpClients() {
		if c.ID == "workbuddy" {
			after = c
		}
	}
	if !after.Configured || after.Command == "" {
		t.Fatalf("写入后状态不符: %+v", after)
	}
	// 再写一次仍只有一个 todo-mcp 条目
	if _, err := svc.InstallMcpClient("workbuddy"); err != nil {
		t.Fatalf("重复写入失败: %v", err)
	}
	servers, _ := mcpServersMap(readJSONMap(t, filepath.Join(wbDir, "mcp.json")), shapeTopServers, false)
	if len(servers) != 1 {
		t.Fatalf("重复写入后条目数 = %d, want 1", len(servers))
	}
}
