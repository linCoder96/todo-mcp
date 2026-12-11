// 进程入口（design-viva.md §3.2）：单 exe 双模式分发。
// - 含 --mcp：MCP 模式，不调用任何 GUI/WebView2 API，不建窗口；
// - 无参数：GUI 模式，Wails v3 + 系统 WebView2 的 web 前端。
//
// 后端 app/store 与 app/mcp 两种模式共用同一份纯 Go 代码，零改动。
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
