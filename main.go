// 进程入口（design-viva.md §3.2）：单 exe 双模式分发。
// - 含 --mcp：MCP 模式，不调用任何 GUI/WebView2 API，不建窗口；
// - 无参数：GUI 模式，Wails v3 + 系统 WebView2 的 web 前端。
//
// 后端 app/store 与 app/mcp 两种模式共用同一份纯 Go 代码，零改动。
//
// Windows 图标与版本信息由 go-winres 生成的 rsrc_windows_{amd64,arm64}.syso 内嵌
// （入库，go build 按 GOOS/GOARCH 自动链接）。改图标或发新 tag 后重新生成：
//   go install github.com/tc-hib/go-winres@latest
//   go generate .
// 缺 syso 时 exe 无图标资源，桌面/开始菜单快捷方式只能显示系统默认图标。
//
//go:generate go-winres simply --arch amd64,arm64 --icon assets/icon.png --manifest gui --product-name "待办 todo-mcp" --file-description "待办 todo-mcp" --copyright linCoder96 --original-filename todo-mcp.exe --file-version git-tag --product-version git-tag
package main

import (
	"os"

	"todo-mcp/app/guiweb"
	appmcp "todo-mcp/app/mcp"
)

// version 由发布流水线 -X main.version=vX.Y.Z 注入（本地构建为空）。
var version = ""

// isMCPMode 判断启动参数是否命中 --mcp（可由入口测试直接验证，不启动 GUI/MCP）。
func isMCPMode(args []string) bool {
	for _, arg := range args {
		if arg == "--mcp" {
			return true
		}
	}
	return false
}

func main() {
	args := os.Args[1:]
	for _, arg := range args {
		if arg == "--version" && version != "" {
			println("todo-mcp " + version)
			return
		}
	}
	if isMCPMode(args) {
		os.Exit(appmcp.Run())
	}
	guiweb.Run(version)
}
