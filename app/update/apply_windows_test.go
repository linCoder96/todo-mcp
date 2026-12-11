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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
