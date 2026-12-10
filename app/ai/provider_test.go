// 共享基建测试：SSE 切分边界（多行 data、注释心跳、无结尾空行、CRLF）与
// 扩展参数解析。
package ai

import (
	"strings"
	"testing"
)

func TestScanSSE(t *testing.T) {
	type ev struct{ event, data string }
	run := func(raw string) []ev {
		var out []ev
		if err := scanSSE(strings.NewReader(raw), func(e sseEvent) error {
			out = append(out, ev{e.Event, e.Data})
			return nil
		}); err != nil {
			t.Fatalf("scanSSE 失败: %v", err)
		}
		return out
	}

	// 基本切分 + 注释心跳行
	got := run("event: a\ndata: 1\n: keep-alive\n\ndata: 2\n\n")
	if len(got) != 2 || got[0].event != "a" || got[0].data != "1" || got[1].data != "2" {
		t.Fatalf("基本切分不对: %+v", got)
	}

	// 多行 data 按 \n 连接；data: 后无空格
	got = run("data:line1\ndata:line2\n\n")
	if len(got) != 1 || got[0].data != "line1\nline2" {
		t.Fatalf("多行 data 不对: %+v", got)
	}

	// 无结尾空行：EOF 时补发最后一条（部分服务端如此收尾）
	got = run("data: tail")
	if len(got) != 1 || got[0].data != "tail" {
		t.Fatalf("EOF 补发不对: %+v", got)
	}

	// CRLF 行尾
	got = run("data: win\r\n\r\n")
	if len(got) != 1 || got[0].data != "win" {
		t.Fatalf("CRLF 不对: %+v", got)
	}

	// handle 报错立即中止
	err := scanSSE(strings.NewReader("data: 1\n\ndata: 2\n\n"), func(e sseEvent) error {
		if e.Data == "1" {
			return errStop
		}
		return nil
	})
	if err != errStop {
		t.Fatalf("handle 错误应中止: %v", err)
	}
}

var errStop = &stopError{}

type stopError struct{}

func (*stopError) Error() string { return "stop" }

func TestParseParams(t *testing.T) {
	p, err := parseParams("")
	if err != nil || p.Temperature != nil || p.MaxTokens != 0 {
		t.Fatalf("空参数应全默认: %+v %v", p, err)
	}
	p, err = parseParams(`{"temperature":0.3,"max_tokens":2048,"unknown":1}`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if p.Temperature == nil || *p.Temperature != 0.3 || p.MaxTokens != 2048 {
		t.Fatalf("解析结果不对: %+v", p)
	}
	if _, err := parseParams("{bad"); err == nil {
		t.Fatalf("非法 JSON 应报错")
	}
}
