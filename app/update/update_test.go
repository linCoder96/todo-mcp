package update

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// ---------- CompareVersion（AC4：数字比较非字典序） ----------

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.6.0", "v0.7.0", -1},
		{"v0.7.0", "v0.6.0", 1},
		{"v0.6.0", "v0.6.0", 0},
		{"v0.10.0", "v0.9.0", 1}, // 字典序会判错，必须数字比较
		{"v0.9.0", "v0.10.0", -1},
		{"v1.0.0", "v1", 0},    // 缺位补零
		{"1.2.3", "v1.2.3", 0}, // v 前缀可缺
		{"v1.2.3", "v1.2.4", -1},
		{"", "v0.1.0", -1},          // 空版本按 0.0.0
		{"garbage", "v0.0.0", 0},    // 非数字段按 0，确定性不 panic
		{"v0.6.0", "v0.6.0-rc1", 0}, // 预发布后缀本期不比较
	}
	for _, c := range cases {
		if got := CompareVersion(c.a, c.b); got != c.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// ---------- Check ----------

// releaseJSON 构造 GitHub releases/latest 响应体（资产名与 release.yml 别名规则一致）。
func releaseJSON(tag string, body string) string {
	arch := runtime.GOARCH
	return fmt.Sprintf(`{
	  "tag_name": %q,
	  "body": %q,
	  "html_url": "https://github.com/linCoder96/todo-mcp/releases/tag/%s",
	  "assets": [
	    {"name": "todo-mcp-%s-windows-%s.zip", "size": 12345678, "browser_download_url": "https://example.com/win.zip"},
	    {"name": "todo-mcp-%s-darwin-arm64.zip", "size": 999, "browser_download_url": "https://example.com/mac.zip"}
	  ]
	}`, tag, body, tag, tag, arch, tag)
}

func TestCheckDevBuildAllowed(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(releaseJSON("v0.7.0", "x")))
	}))
	defer srv.Close()

	st, err := checkAt(context.Background(), srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatalf("dev build checkAt: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	if st.Current != "" || st.Latest != "v0.7.0" || !st.HasUpdate {
		t.Fatalf("status = %+v, want empty current / latest v0.7.0 / hasUpdate", st)
	}
}

func TestCheckUpdateAvailable(t *testing.T) {
	notes := "- 应用内更新安装\n- 修复若干问题"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); !strings.Contains(got, "application/vnd.github") {
			t.Errorf("Accept header = %q, want github json", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(releaseJSON("v0.7.0", notes)))
	}))
	defer srv.Close()

	st, err := checkAt(context.Background(), srv.Client(), srv.URL, "v0.6.0")
	if err != nil {
		t.Fatalf("checkAt: %v", err)
	}
	if st.Current != "v0.6.0" || st.Latest != "v0.7.0" || !st.HasUpdate {
		t.Fatalf("status = %+v, want current v0.6.0 latest v0.7.0 hasUpdate", st)
	}
	if st.Notes != notes {
		t.Errorf("notes = %q, want %q", st.Notes, notes)
	}
	if st.DownloadURL != "https://example.com/win.zip" {
		t.Errorf("download_url = %q, want windows asset", st.DownloadURL)
	}
	if st.AssetSize != 12345678 {
		t.Errorf("asset_size = %d, want 12345678", st.AssetSize)
	}
	if st.DownloadFallback != cnbAssetURL("v0.7.0") {
		t.Errorf("download_fallback = %q, want CNB 直链", st.DownloadFallback)
	}
	if want := runtime.GOOS == "windows"; st.CanInstall != want {
		t.Errorf("can_install = %v, want %v", st.CanInstall, want)
	}
}

func TestCheckSameVersionNoUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(releaseJSON("v0.6.0", "same")))
	}))
	defer srv.Close()

	st, err := checkAt(context.Background(), srv.Client(), srv.URL, "v0.6.0")
	if err != nil {
		t.Fatalf("checkAt: %v", err)
	}
	if st.HasUpdate {
		t.Fatalf("status = %+v, want no update", st)
	}
}

func TestCheckRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"API rate limit exceeded for 1.2.3.4."}`))
	}))
	defer srv.Close()

	_, err := checkAt(context.Background(), srv.Client(), srv.URL, "v0.6.0")
	if err == nil || !strings.Contains(err.Error(), "频率") {
		t.Fatalf("rate limit: err = %v, want 频率 hint", err)
	}
}

func TestCheckServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if _, err := checkAt(context.Background(), srv.Client(), srv.URL, "v0.6.0"); err == nil {
		t.Fatal("500 should be an error")
	}
}

// ---------- Download（AC5 下载侧） ----------

func TestDownloadWritesFileAndReportsProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 200_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
		w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	var lastReceived, lastTotal int64
	var calls int
	err := Download(context.Background(), srv.Client(), srv.URL, dest, func(received, total int64) {
		lastReceived, lastTotal = received, total
		calls++
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read dest: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("dest bytes mismatch: got %d bytes", len(got))
	}
	if lastReceived != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Errorf("final progress = %d/%d, want %d/%d", lastReceived, lastTotal, len(payload), len(payload))
	}
	if calls < 1 {
		t.Error("progress callback never called")
	}
}

func TestDownloadHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	if err := Download(context.Background(), srv.Client(), srv.URL, dest, nil); err == nil {
		t.Fatal("404 should be an error")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("failed download must not leave dest file")
	}
}

// ---------- ExtractExeFromZip（AC5 解压侧） ----------

func buildZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractExeFromZip(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "x.zip")
	want := []byte("MZ new binary")
	if err := os.WriteFile(zipPath, buildZip(t, map[string][]byte{
		"todo-mcp.exe": want,
		"README.md":    []byte("readme"),
	}), 0o644); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "todo-mcp.exe.new")
	if err := ExtractExeFromZip(zipPath, "todo-mcp.exe", out); err != nil {
		t.Fatalf("ExtractExeFromZip: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("extracted bytes = %q, want %q", got, want)
	}
}

func TestExtractExeFromZipMissingEntry(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(zipPath, buildZip(t, map[string][]byte{"README.md": []byte("x")}), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "todo-mcp.exe.new")
	if err := ExtractExeFromZip(zipPath, "todo-mcp.exe", out); err == nil {
		t.Fatal("missing exe entry should be an error")
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("failed extraction must not leave dest file")
	}
}

// ---------- CNB 优先源 ----------

func TestTagFromRedirect(t *testing.T) {
	cases := []struct{ loc, want string }{
		{"/progowner/todo-mcp/-/releases/tag/v0.9.3", "v0.9.3"},
		{"https://cnb.cool/progowner/todo-mcp/-/releases/tag/v0.9.3?x=1", "v0.9.3"},
		{"/releases/tag/v1.2.3/", "v1.2.3"},
		{"/releases/latest", ""},
		{"/releases/tag/0.9.3", ""}, // 缺 v 前缀视为异常
		{"", ""},
	}
	for _, c := range cases {
		if got := tagFromRedirect(c.loc); got != c.want {
			t.Errorf("tagFromRedirect(%q) = %q, want %q", c.loc, got, c.want)
		}
	}
}

func TestCheckCNBAssetReady(t *testing.T) {
	arch := runtime.GOARCH
	assetPath := "/progowner/todo-mcp/-/releases/download/v0.9.3/todo-mcp-v0.9.3-windows-" + arch + ".zip"
	var heads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/progowner/todo-mcp/-/releases/latest":
			http.Redirect(w, r, "/progowner/todo-mcp/-/releases/tag/v0.9.3", http.StatusTemporaryRedirect)
		case assetPath:
			if r.Method != http.MethodHead {
				t.Errorf("method = %s, want HEAD", r.Method)
			}
			heads.Add(1)
			w.Header().Set("Content-Length", "7419278")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, err := checkCNBAt(context.Background(), srv.Client(), srv.URL+"/progowner/todo-mcp", "v0.9.2")
	if err != nil {
		t.Fatalf("checkCNBAt: %v", err)
	}
	if st.Latest != "v0.9.3" || !st.HasUpdate || st.Current != "v0.9.2" {
		t.Fatalf("status = %+v, want latest v0.9.3 hasUpdate", st)
	}
	if st.DownloadURL != srv.URL+assetPath {
		t.Errorf("download_url = %q, want %q", st.DownloadURL, srv.URL+assetPath)
	}
	if st.AssetSize != 7419278 {
		t.Errorf("asset_size = %d, want 7419278", st.AssetSize)
	}
	if st.DownloadFallback != "https://github.com/linCoder96/todo-mcp/releases/download/v0.9.3/"+windowsAssetName("v0.9.3") {
		t.Errorf("download_fallback = %q, want GitHub 直链", st.DownloadFallback)
	}
	if heads.Load() != 1 {
		t.Errorf("HEAD 次数 = %d, want 1", heads.Load())
	}
}

func TestCheckCNBMissingAsset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/progowner/todo-mcp/-/releases/latest" {
			http.Redirect(w, r, "/progowner/todo-mcp/-/releases/tag/v0.9.3", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	st, err := checkCNBAt(context.Background(), srv.Client(), srv.URL+"/progowner/todo-mcp", "v0.9.0")
	if err != nil {
		t.Fatalf("checkCNBAt: %v", err)
	}
	if st.Latest != "v0.9.3" || !st.HasUpdate {
		t.Fatalf("status = %+v, want 版本仍可判定", st)
	}
	// CNB 没挂资产时退回 GitHub 直链，避免"有新版本却装不了"。
	if want := "https://github.com/linCoder96/todo-mcp/releases/download/v0.9.3/" + windowsAssetName("v0.9.3"); st.DownloadURL != want {
		t.Errorf("download_url = %q, want %q", st.DownloadURL, want)
	}
	if st.DownloadFallback != "" || st.AssetSize != 0 {
		t.Errorf("fallback/asset_size = %q/%d, want 空/0", st.DownloadFallback, st.AssetSize)
	}
}

func TestCheckCNBBadResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if _, err := checkCNBAt(context.Background(), srv.Client(), srv.URL+"/p/r", "v0.9.0"); err == nil {
		t.Fatal("500 应返回错误（触发 GitHub 回落）")
	}

	noTag := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/somewhere/else")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer noTag.Close()
	if _, err := checkCNBAt(context.Background(), noTag.Client(), noTag.URL+"/p/r", "v0.9.0"); err == nil {
		t.Fatal("重定向无版本号应返回错误")
	}
}
