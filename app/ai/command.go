// 本机命令执行（2026-12-12 能力缺口 → 2026-12-14 落地，用户拍板不做白名单）：
// GUI 内置 AI 引擎 run_command 工具的底座。助手可执行任意本机命令——打开
// 应用、系统操作、查看文件等任务数据之外的本机动作。
//
// 工程底线（非白名单，不拦命令内容）：
//   - 超时强制杀死（默认 60s，模型可用 timeout_ms 调 1s~300s）；
//   - 输出捕获封顶（防一条命令吐 GB 级日志撑爆上下文），回喂前再按引擎
//     预算二次截断；
//   - Windows 下隐藏子进程控制台窗口（GUI 无控制台，不设标志每个命令都会
//     弹黑框）；输出编码归一——cmd 对管道输出恒为 GBK（chcp 65001 只改
//     控制台写、不改管道写，实测），收字节后按「合法 UTF-8 原样，否则 GBK
//     解码」归一；
//   - ctx 取消（用户点停止）连带杀死子进程。
//
// 纪律同本包：标准库 os/exec、不 import wails、无包级 init 副作用。平台
// 差异收在 command_windows.go / command_other.go（build tag 隔离，非
// Windows 目标的 release 构建走 purego，不触碰 CGO）。
package ai

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// run_command 工具的对外描述（guiweb 引擎叠加到工具清单时使用）。
const (
	CommandToolName   = "run_command"
	CommandToolDesc   = "执行本机命令并返回输出与退出码（Windows 走 cmd，如 start 应用名、dir、copy、tasklist；命令在用户主目录下执行）。用于打开应用、系统操作等任务数据之外的本机动作。破坏性命令（删除、覆盖、结束进程）执行前先向用户复述将要执行的命令。"
	CommandToolSchema = `{"type":"object","properties":{"command":{"type":"string","description":"要执行的命令行"},"timeout_ms":{"type":"integer","description":"超时毫秒数，缺省 60000，范围 1000-300000，超时强制杀死"}},"required":["command"]}`
)

// CommandDirective 注入 system 的命令使用说明（引擎按开关拼接）。
const CommandDirective = "\n\n你还可以调用 run_command 工具执行本机命令（Windows cmd）：打开应用、系统查询、文件操作等，用命令而非猜测回答系统问题；输出可能很长，需要的话用 findstr/head 之类先过滤。执行破坏性命令（删除、覆盖、结束进程、格式化）前，先用一句话向用户复述将要执行的命令。"

// 命令执行的时长与捕获预算。
const (
	commandDefaultTimeout = 60 * time.Second
	commandMinTimeout     = time.Second
	commandMaxTimeout     = 300 * time.Second
	commandCaptureMax     = 64 << 10 // 原始捕获封顶 64KB（防止 GB 级输出撑爆内存）
	// WaitDelay 兜底：即使有孙进程攥着输出管道不放（setsid 逃出进程组等），
	// Wait 最多再等这么久就返回——超时/取消语义不能被孙进程拖穿。
	commandWaitDelay = 2 * time.Second
)

// ClampCommandTimeout 把模型给的毫秒数钳制到 [1s, 300s]，<=0 用默认 60s。
func ClampCommandTimeout(ms int) time.Duration {
	if ms <= 0 {
		return commandDefaultTimeout
	}
	d := time.Duration(ms) * time.Millisecond
	if d < commandMinTimeout {
		return commandMinTimeout
	}
	if d > commandMaxTimeout {
		return commandMaxTimeout
	}
	return d
}

// CommandResult 一次命令执行的产出。
type CommandResult struct {
	Output   string // 合并的 stdout+stderr（已封顶截断）
	ExitCode int    // 进程退出码；被信号/超时杀死时为 -1
	Timeout  bool   // 是否因超时被强制杀死
}

// RunCommand 执行一条命令（平台实现在 build-tag 分文件里）。command 为空
// 报错；ctx 取消连带杀死子进程。
func RunCommand(ctx context.Context, command string, timeout time.Duration) (CommandResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return CommandResult{}, fmt.Errorf("命令为空")
	}
	if timeout <= 0 {
		timeout = commandDefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stdout, stderr = newLimitedBuffer(commandCaptureMax), newLimitedBuffer(commandCaptureMax)
	cmd, err := buildCommand(runCtx, command, stdout, stderr)
	if err != nil {
		return CommandResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return CommandResult{}, fmt.Errorf("启动命令失败: %w", err)
	}
	err = cmd.Wait()
	res := CommandResult{
		Output:   decodeOutput(mergeCommandOutput(stdout.Bytes(), stderr.Bytes())),
		ExitCode: -1,
	}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	switch {
	case runCtx.Err() != nil && ctx.Err() == nil:
		res.Timeout = true
		res.Output += fmt.Sprintf("\n…（超过 %s 已强制终止）", timeout)
		return res, nil // 超时不是执行错误：输出与已跑出的部分照常回喂
	case ctx.Err() != nil:
		return res, fmt.Errorf("命令被取消")
	case err != nil:
		// 退出码非 0 是正常执行结果（模型要看输出诊断），不算 error；
		// 只有没法拿到进程状态（启动后异常）才带 err 出去。
		if cmd.ProcessState == nil {
			return res, fmt.Errorf("命令执行异常: %w", err)
		}
	}
	return res, nil
}

// mergeCommandOutput 合并 stdout/stderr：按「stdout 为主、stderr 补在尾」
// 拼（执行器没有交错时间戳，保持稳定顺序）。
func mergeCommandOutput(stdout, stderr []byte) []byte {
	var b bytes.Buffer
	if s := bytes.TrimSpace(stdout); len(s) > 0 {
		b.Write(s)
	}
	if s := bytes.TrimSpace(stderr); len(s) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n[stderr]\n")
		}
		b.Write(s)
	}
	return b.Bytes()
}

// decodeOutput 输出编码归一：合法 UTF-8 原样返回；否则按 GBK 解码（中文
// Windows 的控制台程序对管道输出恒为 GBK——实测 chcp 65001 只改控制台写、
// 不改管道写）；GBK 也解不动时保持原样并标注。
func decodeOutput(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	if dec, err := simplifiedchinese.GBK.NewDecoder().Bytes(b); err == nil && utf8.Valid(dec) {
		return string(dec)
	}
	return string(b) + "\n…（输出含无法识别的非 UTF-8 字节）"
}

// newLimitedBuffer 封顶写入缓冲（max 必须显式给，零值会丢一切输出——实测坑）。
func newLimitedBuffer(max int) *limitedBuffer {
	return &limitedBuffer{max: max}
}

// limitedBuffer 封顶写入缓冲：超过 max 丢弃后续（记录截断）。
type limitedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.max {
		room := l.max - l.buf.Len()
		if room > 0 {
			l.buf.Write(p[:room])
		}
		l.truncated = true
		return len(p), nil // 吞掉写入错误，让子进程继续跑完（管道不阻塞）
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) Bytes() []byte {
	out := make([]byte, 0, l.buf.Len()+32)
	out = append(out, l.buf.Bytes()...)
	if l.truncated {
		out = append(out, "\n…（输出超长已截断）"...)
	}
	return out
}
