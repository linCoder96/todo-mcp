package guiweb

import (
	"errors"
	"testing"

	"todo-mcp/app/update"
)

// TestAppVersionPlumbing 版本注入透传到服务（本地构建默认空串）。AC1 前半。
func TestAppVersionPlumbing(t *testing.T) {
	svc, _ := newTestService(t)
	if got := svc.AppVersion(); got != "" {
		t.Fatalf("default appVersion = %q, want empty", got)
	}
	svc.appVersion = "v0.6.0"
	if got := svc.AppVersion(); got != "v0.6.0" {
		t.Fatalf("appVersion = %q, want v0.6.0", got)
	}
}

// TestCheckUpdateDevBuild 开发构建拒绝检查且不发网络请求
// （ErrDevBuild 在 checkAt 的网络请求之前返回）。AC1 后半。
func TestCheckUpdateDevBuild(t *testing.T) {
	svc, _ := newTestService(t)
	_, err := svc.CheckUpdate()
	if !errors.Is(err, update.ErrDevBuild) {
		t.Fatalf("CheckUpdate err = %v, want ErrDevBuild", err)
	}
}

// TestApplyUpdateValidation 入参校验：nil/无更新/非 https 地址全部拒绝，
// 不会触碰文件系统（成功路径的替换逻辑由 app/update 测试覆盖）。AC6 防护面。
func TestApplyUpdateValidation(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.ApplyUpdate(nil); err == nil {
		t.Fatal("nil status should fail")
	}
	if err := svc.ApplyUpdate(&update.Status{}); err == nil {
		t.Fatal("no-update status should fail")
	}
	st := &update.Status{HasUpdate: true, DownloadURL: "http://example.com/x.zip"}
	if err := svc.ApplyUpdate(st); err == nil {
		t.Fatal("non-https url should fail")
	}
}
