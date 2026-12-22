// 本地 AI 客户端一键接入（设置页「MCP 接入」）：
// 自动检测本机已安装的 MCP 客户端（WorkBuddy / ZCode / Claude Desktop），
// 把 todo-mcp server 合并写入其配置文件——不覆盖其它 server，写前留一次
// 备份（<配置>.todo-mcp.bak），配置解析失败直接报错不落盘。
package guiweb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// McpClientInfo 一个可一键接入的 AI 客户端及其当前状态。
type McpClientInfo struct {
	ID         string `json:"id"`         // 客户端标识（InstallMcpClient 入参）
	Name       string `json:"name"`       // 展示名
	ConfigPath string `json:"configPath"` // MCP 配置文件的绝对路径
	Installed  bool   `json:"installed"`  // 是否检测到该客户端
	Configured bool   `json:"configured"` // 配置里是否已有 todo-mcp 条目
	Command    string `json:"command"`    // 现有 todo-mcp 条目的 command（未接入为空）
}

// mcpClientSpec 单个客户端的接入规格：配置文件位置 + 配置形状 + 安装检测目录。
type mcpClientSpec struct {
	ID        string
	Name      string
	Config    string
	Shape     string // "mcpServers"（顶层）| "mcp.servers"（ZCode）
	DetectDir string
}

const (
	mcpServerName   = "todo-mcp"
	mcpServerArg    = "--mcp"
	shapeTopServers = "mcpServers"
	shapeMcpServers = "mcp.servers"
)

// mcpClientSpecs 按平台给出客户端配置文件位置（home=用户目录，appData=Windows %APPDATA%）。
func mcpClientSpecs(home, appData string) []mcpClientSpec {
	claudeDir := filepath.Join(home, ".config", "Claude")
	switch runtime.GOOS {
	case "windows":
		claudeDir = filepath.Join(appData, "Claude")
	case "darwin":
		claudeDir = filepath.Join(home, "Library", "Application Support", "Claude")
	}
	return []mcpClientSpec{
		{
			ID:        "workbuddy",
			Name:      "WorkBuddy",
			Config:    filepath.Join(home, ".workbuddy", "mcp.json"),
			Shape:     shapeTopServers,
			DetectDir: filepath.Join(home, ".workbuddy"),
		},
		{
			ID:        "zcode",
			Name:      "ZCode",
			Config:    filepath.Join(home, ".zcode", "cli", "config.json"),
			Shape:     shapeMcpServers,
			DetectDir: filepath.Join(home, ".zcode"),
		},
		{
			ID:        "claude",
			Name:      "Claude Desktop",
			Config:    filepath.Join(claudeDir, "claude_desktop_config.json"),
			Shape:     shapeTopServers,
			DetectDir: claudeDir,
		},
	}
}

// McpClients 探测本机 AI 客户端（已安装的排在前面）及各自是否已接入 todo-mcp。
// 不做任何写入；目录扫描失败的部分按未安装处理。
func (s *TaskService) McpClients() []McpClientInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		return []McpClientInfo{}
	}
	return detectMcpClients(mcpClientSpecs(home, os.Getenv("APPDATA")))
}

// detectMcpClients 按规格探测各客户端状态。
func detectMcpClients(specs []mcpClientSpec) []McpClientInfo {
	out := make([]McpClientInfo, 0, len(specs))
	for _, sp := range specs {
		info := McpClientInfo{ID: sp.ID, Name: sp.Name, ConfigPath: sp.Config}
		info.Installed = isDir(sp.DetectDir) || isFile(sp.Config)
		if cmd, ok := readInstalledCommand(sp); ok {
			info.Configured = true
			info.Command = cmd
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Installed && !out[j].Installed })
	return out
}

// InstallMcpClient 把 todo-mcp server 写入指定客户端的 MCP 配置（合并，不覆盖其它
// server）。返回写入后的客户端状态；客户端未安装、配置损坏或写盘失败都返回错误。
func (s *TaskService) InstallMcpClient(id string) (McpClientInfo, error) {
	exe := s.ExePath()
	if exe == "" {
		return McpClientInfo{}, fmt.Errorf("无法定位当前程序路径")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return McpClientInfo{}, fmt.Errorf("无法定位用户目录: %w", err)
	}
	for _, sp := range mcpClientSpecs(home, os.Getenv("APPDATA")) {
		if sp.ID == id {
			return installMcpClient(sp, exe)
		}
	}
	return McpClientInfo{}, fmt.Errorf("不支持的 AI 客户端: %s", id)
}

// installMcpClient 合并写入单个客户端配置；首次写入前备份原文件（只备一次，
// 保留接入 todo-mcp 之前的原样配置）。
func installMcpClient(sp mcpClientSpec, exePath string) (McpClientInfo, error) {
	info := McpClientInfo{ID: sp.ID, Name: sp.Name, ConfigPath: sp.Config}
	if !isDir(sp.DetectDir) && !isFile(sp.Config) {
		return info, fmt.Errorf("未检测到 %s，请先安装并启动过该客户端", sp.Name)
	}
	raw, err := os.ReadFile(sp.Config)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return info, fmt.Errorf("读取 %s 失败: %w", sp.Config, err)
	}
	root := map[string]any{}
	if exists && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &root); err != nil {
			return info, fmt.Errorf("%s 不是合法 JSON 配置，未做修改: %w", sp.Config, err)
		}
	}
	servers, err := mcpServersMap(root, sp.Shape, true)
	if err != nil {
		return info, err
	}
	// 幂等键按「command 指向 todo-mcp 可执行文件」识别，不只看 key 名：
	// 用户已有条目可能叫 todo（本机 ZCode/Pi 就是这样）且指向旧路径，原地更新
	// 该 key 才不会追加第二个 todo server（否则客户端重启后重复挂载工具）。
	key, existing := findTodoEntry(servers)
	if key == "" {
		key = mcpServerName
	}
	entry := existing
	if entry == nil {
		entry = map[string]any{}
	}
	entry["command"] = exePath
	entry["args"] = []string{mcpServerArg}
	if sp.Shape == shapeMcpServers && entry["type"] == nil {
		entry["type"] = "stdio"
	}
	servers[key] = entry
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return info, fmt.Errorf("序列化配置失败: %w", err)
	}
	out = append(out, '\n')
	if exists && !isFile(sp.Config+".todo-mcp.bak") {
		if err := os.WriteFile(sp.Config+".todo-mcp.bak", raw, 0o644); err != nil {
			return info, fmt.Errorf("备份原配置失败: %w", err)
		}
	}
	if err := writeFileAtomic(sp.Config, out, 0o644); err != nil {
		return info, fmt.Errorf("写入配置失败: %w", err)
	}
	info.Installed = true
	info.Configured = true
	info.Command = exePath
	return info, nil
}

// readInstalledCommand 读配置里已接入的 todo-mcp 条目（任意 key）的 command；
// 不存在/非法/无此条目返回 false。
func readInstalledCommand(sp mcpClientSpec) (string, bool) {
	raw, err := os.ReadFile(sp.Config)
	if err != nil {
		return "", false
	}
	root := map[string]any{}
	if json.Unmarshal(raw, &root) != nil {
		return "", false
	}
	servers, err := mcpServersMap(root, sp.Shape, false)
	if err != nil || servers == nil {
		return "", false
	}
	key, entry := findTodoEntry(servers)
	if key == "" || entry == nil {
		return "", false
	}
	cmd, _ := entry["command"].(string)
	return cmd, true
}

// findTodoEntry 在 servers 里找已接入的 todo-mcp 条目：
// 优先 key 正好是 "todo-mcp"，否则按 key 排序找第一个 command 指向
// todo-mcp 可执行文件（basename 为 todo-mcp.exe / todo-mcp）的条目。
// 返回 key 与条目对象；没有则返回 "", nil。
func findTodoEntry(servers map[string]any) (string, map[string]any) {
	if entry, ok := servers[mcpServerName].(map[string]any); ok {
		if cmd, _ := entry["command"].(string); cmd != "" {
			return mcpServerName, entry
		}
	}
	keys := make([]string, 0, len(servers))
	for k := range servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		entry, ok := servers[k].(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := entry["command"].(string)
		if isTodoMcpCommand(cmd) {
			return k, entry
		}
	}
	return "", nil
}

// isTodoMcpCommand 判断 command 是否指向 todo-mcp 可执行文件（只看 basename，
// 不关心目录/盘符与正反斜杠；Windows 为 todo-mcp.exe，其它平台为 todo-mcp）。
func isTodoMcpCommand(cmd string) bool {
	cmd = strings.Trim(strings.TrimSpace(cmd), `"`)
	if cmd == "" {
		return false
	}
	normalized := strings.ReplaceAll(cmd, `\`, "/")
	base := strings.ToLower(normalized[strings.LastIndex(normalized, "/")+1:])
	return base == "todo-mcp.exe" || base == "todo-mcp"
}

// mcpServersMap 按配置形状定位（或创建）servers 对象。
// create=false 时字段缺失或类型不符返回 nil, nil / 错误，不做任何改动。
func mcpServersMap(root map[string]any, shape string, create bool) (map[string]any, error) {
	switch shape {
	case shapeTopServers:
		return childMap(root, "mcpServers", create)
	case shapeMcpServers:
		mcp, err := childMap(root, "mcp", create)
		if err != nil || mcp == nil {
			return nil, err
		}
		return childMap(mcp, "servers", create)
	default:
		return nil, fmt.Errorf("未知配置形状: %s", shape)
	}
}

// childMap 取 parent[key] 的对象值；缺失时按 create 决定创建空对象或返回 nil。
func childMap(parent map[string]any, key string, create bool) (map[string]any, error) {
	raw, ok := parent[key]
	if !ok || raw == nil {
		if !create {
			return nil, nil
		}
		m := map[string]any{}
		parent[key] = m
		return m, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("配置字段 %s 不是对象，未做修改", key)
	}
	return m, nil
}

// writeFileAtomic 同目录临时文件 + rename，避免半截写入损坏客户端配置。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".todo-mcp-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
