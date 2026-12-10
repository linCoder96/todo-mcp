// mobile_config（移动端配对持久化）读写测试：临时库验证回路，不碰真实数据。
package store

import (
	"path/filepath"
	"testing"
)

func TestMobileConfigRoundTrip(t *testing.T) {
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)

	// 首启：无行 = 未配对
	cfg, err := repo.LoadMobileConfig()
	if err != nil {
		t.Fatalf("无行应无错: %v", err)
	}
	if cfg != nil {
		t.Fatalf("无行应返回 nil，实际 %+v", cfg)
	}

	// 写入后读回一致
	want := &MobileConfig{Token: "a1b2c3d4e5f60718293a4b5c6d7e8f90", Port: 52880}
	if err := repo.SaveMobileConfig(want); err != nil {
		t.Fatalf("保存配对失败: %v", err)
	}
	got, err := repo.LoadMobileConfig()
	if err != nil {
		t.Fatalf("读取配对失败: %v", err)
	}
	if got == nil || got.Token != want.Token || got.Port != want.Port {
		t.Fatalf("读回不一致: got=%+v want=%+v", got, want)
	}

	// 覆盖写（重新生成令牌/端口回退后的回写路径）
	want2 := &MobileConfig{Token: "ffffffffffffffffffffffffffffffff", Port: 0}
	if err := repo.SaveMobileConfig(want2); err != nil {
		t.Fatalf("覆盖保存失败: %v", err)
	}
	got2, _ := repo.LoadMobileConfig()
	if got2 == nil || got2.Token != want2.Token || got2.Port != 0 {
		t.Fatalf("覆盖后读回不一致: %+v", got2)
	}
}

func TestSaveMobileConfigValidation(t *testing.T) {
	db, err := OpenAt(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)

	// 空令牌与 nil 拒绝落库（配对缺令牌是程序错误）
	if err := repo.SaveMobileConfig(&MobileConfig{Token: "  ", Port: 1}); err == nil {
		t.Fatalf("空白令牌应报错")
	}
	if err := repo.SaveMobileConfig(nil); err == nil {
		t.Fatalf("nil 配置应报错")
	}
	if err := repo.SaveMobileConfig(&MobileConfig{Token: "ok", Port: 70000}); err == nil {
		t.Fatalf("端口越界应报错")
	}
	if cfg, _ := repo.LoadMobileConfig(); cfg != nil {
		t.Fatalf("校验失败后不应落行，实际 %+v", cfg)
	}
}
