// 存储位置 bindings 测试：临时配置目录 + 临时库，不碰真实数据。
package guiweb

import (
	"os"
	"path/filepath"
	"testing"

	"todo-mcp/app/store"
)

func TestStorageBindings(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("APPDATA", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	if err := store.SetDataLocation(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetDataLocation("") })

	svc, repo := newTestService(t)
	info, err := svc.StorageInfo()
	if err != nil {
		t.Fatalf("读取存储概况失败: %v", err)
	}
	root, _ := repo.DataRoot()
	// 测试库不在默认目录，因此 Custom 为 true；只校验路径来源与默认目录可用。
	if info.Dir != root || info.DefaultDir == "" || info.DBPath != filepath.Join(root, "todo.db") {
		t.Fatalf("初次概况不对: %+v root=%s", info, root)
	}

	dst := filepath.Join(t.TempDir(), "自定义位置")
	st, err := svc.InspectStorageDir(dst)
	if err != nil || st.Exists || !st.Empty || st.HasDatabase {
		t.Fatalf("候选目录探测不对: %+v %v", st, err)
	}

	after, err := svc.ChangeStorage(dst, false)
	if err != nil {
		t.Fatalf("切换存储位置失败: %v", err)
	}
	if !after.Custom || after.Dir != dst {
		t.Fatalf("切换后概况不对: %+v", after)
	}
	if _, err := os.Stat(filepath.Join(dst, "todo.db")); err != nil {
		t.Fatalf("新位置应有数据库快照: %v", err)
	}
	// 指针生效：DataDir 指向新位置，后续启动（含 MCP）读同一处。
	if got, err := store.DataDir(); err != nil || got != dst {
		t.Fatalf("DataDir 未跟随切换: %q %v", got, err)
	}
}
