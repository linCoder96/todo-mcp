// 应用内更新（GUI 装配层）：版本读取 + 检查 + 下载安装。
// 核心逻辑在 app/update（纯 Go），本文件只做 wails 服务绑定与事件出口；
// 事件形态与 app/ai 同构（updateEmit 由 gui.Run 注入，nil 安全）。
package guiweb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"todo-mcp/app/update"
)

// updateEmit 更新事件出口（gui.Run 注入 app.Event.Emit 包装；nil 安全）。
var updateEmit func(event string, payload map[string]any)

func emitUpdate(event string, payload map[string]any) {
	if updateEmit != nil {
		updateEmit(event, payload)
	}
}

// AppVersion 当前应用版本（-X main.version 注入；本地构建为空串，
// 前端显示「本地构建」，仍可检查并安装最新发布版本）。
func (s *TaskService) AppVersion() string {
	return s.appVersion
}

// ExePath 当前可执行文件绝对路径（设置页「本地接入」的 MCP 配置 JSON 用）。
// 解析符号链接取真实路径（同 ApplyUpdate 口径）；获取失败返回空串，
// 前端回退占位路径并提示手改。
func (s *TaskService) ExePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe
}

// CheckUpdate 检查最新发布版本（默认 CNB 镜像，失败回落 GitHub Releases）；本地构建（版本为空）同样可查、
// 可装（安装后即为带版本号的正式构建）。同步 RPC（单次 GET，前端 await 即可）。
func (s *TaskService) CheckUpdate() (*update.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return update.Check(ctx, s.appVersion)
}

// ApplyUpdate 下载更新包并自替换当前 exe（仅 Windows；其它平台返回
// update.ErrUnsupported）。下载进度以 update:progress 事件推前端（约每
// 64KB 一次）；成功后发 update:done 并延迟 600ms 退出进程（让前端先渲染
// 「即将重启」提示，同时释放单实例锁），新进程由更新器里约 2 秒的延迟命令拉起。
func (s *TaskService) ApplyUpdate(st *update.Status) error {
	if st == nil || !st.HasUpdate {
		return errors.New("没有可用的更新")
	}
	// 自替换 exe 只认 https：主源与备源同一红线（status 经前端回传，按不可信输入校验）。
	if !strings.HasPrefix(st.DownloadURL, "https://") {
		return errors.New("更新包地址无效")
	}
	if st.DownloadFallback != "" && !strings.HasPrefix(st.DownloadFallback, "https://") {
		return errors.New("更新包备选地址无效")
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位当前程序: %w", err)
	}
	// 解析真实路径（符号链接场景下重命名必须落在实际文件上）。
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := update.Apply(ctx, nil, st, exe, nil, func(received, total int64) {
		emitUpdate("update:progress", map[string]any{
			"received": received,
			"total":    total,
		})
	}); err != nil {
		return err
	}
	emitUpdate("update:done", map[string]any{"version": st.Latest})
	go func() {
		time.Sleep(600 * time.Millisecond)
		if s.quit != nil {
			s.quit()
		}
	}()
	return nil
}
