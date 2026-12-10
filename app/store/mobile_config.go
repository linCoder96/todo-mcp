// 移动端扫码访问的配对持久化（2026-12-10）：局域网移动端服务的访问令牌与
// 端口落库（mobile_config 单行表，v10 迁移），重启后 URL 稳定——手机扫码
// 一次长期可用，不再每次启动重新配对。
//
// 写入方只有 GUI 装配层（guiweb/mobile.go）：启动时读，成功监听后把实际
// 端口/令牌写回；设置页「重新生成令牌」也经它落库。MCP 模式不启动移动端
// 服务，不读写本表。与 app_prefs 分表的原因见 migrate.go schemaV10 注释。
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// MobileConfig 是移动端服务的持久配对信息。
type MobileConfig struct {
	// Token 是 Bearer 访问令牌（32 hex 字符；应用层只要求非空）。
	Token string
	// Port 是优先复用的固定端口；0 = 未固定（首启或上次端口被占回退随机端口）。
	Port int
}

const mobileConfigID = 1 // 单行表固定主键

// LoadMobileConfig 读取配对信息；无行或 token 为空返回 nil（视为未配对，
// 调用方按首启处理），其余库错误原样上抛（表缺失=迁移失败，不应吞掉）。
func (r *TaskRepo) LoadMobileConfig() (*MobileConfig, error) {
	var token string
	var port int
	err := r.db.QueryRow(`SELECT token, port FROM mobile_config WHERE id = ?`, mobileConfigID).
		Scan(&token, &port)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取移动端配对失败: %w", err)
	}
	if strings.TrimSpace(token) == "" {
		return nil, nil
	}
	return &MobileConfig{Token: token, Port: port}, nil
}

// SaveMobileConfig 全量覆盖写入配对信息（UPSERT，可重复调用）。
// token 为空视为程序错误（调用方应先生成令牌），直接报错不落库。
func (r *TaskRepo) SaveMobileConfig(cfg *MobileConfig) error {
	if cfg == nil || strings.TrimSpace(cfg.Token) == "" {
		return fmt.Errorf("移动端配对缺少令牌")
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return fmt.Errorf("移动端端口非法: %d", cfg.Port)
	}
	_, err := r.db.ExecContext(context.Background(),
		`INSERT INTO mobile_config (id, token, port) VALUES (?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET token = excluded.token, port = excluded.port`,
		mobileConfigID, cfg.Token, cfg.Port)
	if err != nil {
		return fmt.Errorf("保存移动端配对失败: %w", err)
	}
	return nil
}
