// 命令执行器测试：回显（中文编码）、退出码、超时杀死、捕获封顶、空命令。
// 只用无害命令（echo/ping/cat）；真机编码行为以 Windows cmd 为准。
package ai

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClampCommandTimeout(t *testing.T) {
	if ClampCommandTimeout(0) != commandDefaultTimeout {
		t.Fatalf("缺省应为 60s")
	}
	if ClampCommandTimeout(500) != commandMinTimeout {
		t.Fatalf("过小应钳到 1s")
	}
	if ClampCommandTimeout(10_000) != 10*time.Second {
		t.Fatalf("正常值应原样")
	}
	if ClampCommandTimeout(999_999) != commandMaxTimeout {
		t.Fatalf("过大应钳到 300s")
	}
}

func TestRunCommandEcho(t *testing.T) {
	res, err := RunCommand(context.Background(), "echo 探针中文", 0)
	if err != nil {
		t.Fatalf("echo 失败: %v", err)
	}
	if res.ExitCode != 0 || res.Timeout {
		t.Fatalf("退出码/超时标志不对: %+v", res)
	}
	if !strings.Contains(res.Output, "探针中文") {
		// 中文回显依赖控制台输出码页是 GBK（cp936，中文 Windows 的默认值）：
		// en-US 机器的 cmd 对管道按 OEM 码页编码，中文只会变 '?'——那是环境
		// 差异不是产品缺陷（decodeOutput 对真实 GBK 输出照常归一），按码页放宽。
		if cp := pipeCodePage(t); runtime.GOOS == "windows" && cp != 936 {
			t.Skipf("控制台输出码页 %d 非 GBK，中文回显断言不适用（输出 %q）", cp, res.Output)
		}
		t.Fatalf("中文输出应经 GBK 解码归一: %q", res.Output)
	}
}

// pipeCodePage 探测 cmd 对管道用的输出码页（chcp 报告的就是它）；探测失败返回 -1。
func pipeCodePage(t *testing.T) int {
	t.Helper()
	res, err := RunCommand(context.Background(), "chcp", 0)
	if err != nil {
		return -1
	}
	fields := strings.Fields(res.Output)
	if len(fields) == 0 {
		return -1
	}
	n, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return -1
	}
	return n
}

func TestRunCommandExitCode(t *testing.T) {
	res, err := RunCommand(context.Background(), "exit 3", 0)
	if err != nil {
		t.Fatalf("非零退出码不是 error: %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("退出码应为 3: %+v", res)
	}
	if !strings.Contains(res.Output, "") || strings.Contains(res.Output, "启动命令失败") {
		t.Fatalf("输出不该有执行错误痕迹: %q", res.Output)
	}
}

func TestRunCommandStderr(t *testing.T) {
	// 两条平台分支都直接产出 stderr 文本
	command := "dir 不存在的目录诶 2>&1" // windows：cmd 报错走 stderr
	if runtime.GOOS != "windows" {
		command = "ls /nonexistent-dir-xyz 2>&1"
	}
	res, err := RunCommand(context.Background(), command, 0)
	if err != nil {
		t.Fatalf("stderr 场景不该 error: %v", err)
	}
	if res.Output == "" {
		t.Fatalf("stderr 应进捕获: %+v", res)
	}
}

func TestRunCommandTimeout(t *testing.T) {
	command := "ping -n 3 127.0.0.1" // ~2 秒
	if runtime.GOOS != "windows" {
		command = "sleep 3"
	}
	start := time.Now()
	res, err := RunCommand(context.Background(), command, ClampCommandTimeout(500)) // 钳到 1s
	if err != nil {
		t.Fatalf("超时不是 error: %v", err)
	}
	if !res.Timeout {
		t.Fatalf("应标记超时: %+v", res)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超时应尽快杀死（实际 %s）", elapsed)
	}
	if !strings.Contains(res.Output, "强制终止") {
		t.Fatalf("输出应标注终止: %q", res.Output)
	}
}

func TestRunCommandCaptureCap(t *testing.T) {
	// 造一个 ~100KB 文本文件再输出，验证 64KB 封顶 + 截断标注
	dir := t.TempDir()
	path := filepath.Join(dir, "big.txt")
	big := strings.Repeat("a", 30) + "\r\n"
	var b strings.Builder
	for i := 0; i < 3500; i++ { // ~105KB
		b.WriteString(big)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("造大文件失败: %v", err)
	}
	command := "type \"" + path + "\""
	if runtime.GOOS != "windows" {
		command = "cat \"" + path + "\""
	}
	res, err := RunCommand(context.Background(), command, 0)
	if err != nil {
		t.Fatalf("大输出不该 error: %v", err)
	}
	if len(res.Output) > commandCaptureMax+200 { // 封顶 + 截断标注余量
		t.Fatalf("输出应封顶在 64KB 附近: %d", len(res.Output))
	}
	if !strings.Contains(res.Output, "输出超长已截断") {
		t.Fatalf("应标注截断: %q", res.Output[len(res.Output)-80:])
	}
}

func TestRunCommandEmpty(t *testing.T) {
	if _, err := RunCommand(context.Background(), "  ", 0); err == nil {
		t.Fatalf("空命令应报错")
	}
}
