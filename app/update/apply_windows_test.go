//go:build windows

package update

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestApplySelfReplace 演练完整自替换：下载 zip → 解出 exe → 旧 exe 改名 .old
// → 新 exe 就位 → 延迟重启命令交给注入的 executor（AC6）。
func TestApplySelfReplace(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "todo-mcp.exe")
	if err := os.WriteFile(exePath, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}

	newBin := []byte("NEW BINARY")
	zipBytes := buildZip(t, map[string][]byte{"todo-mcp.exe": newBin, "README.md": []byte("r")})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(zipBytes)
	}))
	defer srv.Close()

	var (
		gotName string
		gotArgs []string
		gotDir  string
	)
	exec := func(name string, args []string, d string) error {
		gotName, gotArgs, gotDir = name, args, d
		return nil
	}
	var progressCalls int
	st := &Status{
		Current:     "v0.6.0",
		Latest:      "v0.7.0",
		HasUpdate:   true,
		DownloadURL: srv.URL + "/z.zip",
		AssetSize:   int64(len(zipBytes)),
		CanInstall:  true,
	}
	if err := Apply(context.Background(), srv.Client(), st, exePath, exec, func(received, total int64) {
		progressCalls++
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// 新 exe 就位
	gotNew, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatalf("read new exe: %v", err)
	}
	if !bytes.Equal(gotNew, newBin) {
		t.Fatalf("exe content = %q, want new binary", gotNew)
	}
	// 旧 exe 改名保留（可回滚）
	gotOld, err := os.ReadFile(exePath + ".old")
	if err != nil {
		t.Fatalf("read .old: %v", err)
	}
	if string(gotOld) != "OLD BINARY" {
		t.Fatalf(".old content = %q, want OLD BINARY", gotOld)
	}
	// 重启命令：cmd /c ... start todo-mcp.exe，cwd=exe 目录
	if gotName != "cmd" {
		t.Errorf("restart command = %q, want cmd", gotName)
	}
	joined := strings.Join(gotArgs, " ")
	for _, want := range []string{"/c", "ping -n 3", "start todo-mcp.exe"} {
		if !strings.Contains(joined, want) {
			t.Errorf("restart args %q missing %q", joined, want)
		}
	}
	if gotDir != dir {
		t.Errorf("restart dir = %q, want %q", gotDir, dir)
	}
	if progressCalls == 0 {
		t.Error("download progress never reported")
	}
	// 没有遗留临时文件
	for _, leftover := range []string{exePath + ".new"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Errorf("leftover temp file %s", leftover)
		}
	}

	// 下次启动清理 .old
	CleanupOld(exePath)
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Error(".old should be removed by CleanupOld")
	}
}

// TestApplyDownloadFailureLeavesExeIntact 下载失败不得动当前 exe。
func TestApplyDownloadFailureLeavesExeIntact(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "todo-mcp.exe")
	if err := os.WriteFile(exePath, []byte("OLD BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	st := &Status{HasUpdate: true, DownloadURL: srv.URL + "/z.zip"}
	exec := func(name string, args []string, d string) error {
		t.Fatal("executor must not run when download fails")
		return nil
	}
	if err := Apply(context.Background(), srv.Client(), st, exePath, exec, nil); err == nil {
		t.Fatal("Apply should fail on download error")
	}
	got, err := os.ReadFile(exePath)
	if err != nil || string(got) != "OLD BINARY" {
		t.Fatalf("exe must stay intact, got %q err=%v", got, err)
	}
}

// TestApplyFallbackDownload 主源 404（断流/资产缺失）时改用备源重试并成功替换。
func TestApplyFallbackDownload(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "todo-mcp.exe")
	if err := os.WriteFile(exePath, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	newBin := []byte("NEW VIA FALLBACK")
	zipBytes := buildZip(t, map[string][]byte{"todo-mcp.exe": newBin})

	var primaryHits, fallbackHits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/primary.zip":
			primaryHits++
			http.NotFound(w, r)
		case "/fallback.zip":
			fallbackHits++
			w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := &Status{
		Latest:           "v0.9.3",
		HasUpdate:        true,
		DownloadURL:      srv.URL + "/primary.zip",
		DownloadFallback: srv.URL + "/fallback.zip",
		CanInstall:       true,
	}
	var lastProgress int64 = -1
	if err := Apply(context.Background(), srv.Client(), st, exePath, func(string, []string, string) error { return nil },
		func(received, _ int64) { lastProgress = received }); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if primaryHits != 1 || fallbackHits != 1 {
		t.Fatalf("请求次数 primary=%d fallback=%d, want 1/1", primaryHits, fallbackHits)
	}
	got, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatalf("read exe: %v", err)
	}
	if !bytes.Equal(got, newBin) {
		t.Fatalf("exe content = %q, want fallback binary", got)
	}
	if lastProgress != int64(len(newBin)) && lastProgress <= 0 {
		t.Fatalf("进度回调异常: %d", lastProgress)
	}
}

// TestApplyFallbackAlsoFails 主备都失败时返回错误且不动现有 exe。
func TestApplyFallbackAlsoFails(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "todo-mcp.exe")
	if err := os.WriteFile(exePath, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	st := &Status{Latest: "v0.9.3", HasUpdate: true, DownloadURL: srv.URL + "/a.zip", DownloadFallback: srv.URL + "/b.zip", CanInstall: true}
	err := Apply(context.Background(), srv.Client(), st, exePath, func(string, []string, string) error { return nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "备源") {
		t.Fatalf("err = %v, want 双方失败提示", err)
	}
	if got, _ := os.ReadFile(exePath); string(got) != "OLD" {
		t.Fatalf("exe 被改动: %q", got)
	}
}

// TestApplyRejectsPlainHTTP 更新包地址只认 https：明文 http 主源/备源都拒绝。
func TestApplyRejectsPlainHTTP(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "todo-mcp.exe")
	if err := os.WriteFile(exePath, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := "http://example.com/todo-mcp.zip"
	if err := Apply(context.Background(), nil, &Status{DownloadURL: plain, CanInstall: true}, exePath, nil, nil); err == nil {
		t.Fatal("http 主源应被拒绝")
	}

	// 主源 404 后，http 备源不得被使用（不发请求，直接失败）。
	var hits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	st := &Status{DownloadURL: srv.URL + "/a.zip", DownloadFallback: plain, CanInstall: true}
	if err := Apply(context.Background(), srv.Client(), st, exePath, nil, nil); err == nil {
		t.Fatal("http 备源应被拒绝")
	}
	if hits != 1 {
		t.Fatalf("只应请求主源一次，hits=%d", hits)
	}
	if got, _ := os.ReadFile(exePath); string(got) != "OLD" {
		t.Fatalf("exe 被改动: %q", got)
	}
}
