// 聊天附件（2026-12-15，schema v18）：GUI 内置 AI 对话的图片/文件附件。
//
// 文件本体存 <数据库目录>/chat/<session_id>/<uuid><ext>，元数据随消息落库
// （ai_messages.attachments_json）。图片作为多模态内容发给模型；文本文件在
// 构造请求时内联正文；其余二进制文件只给出落盘路径，助手需要时用
// run_command 按路径读取。不把 base64 写进 content 列（20 万字符上限，
// 且历史回放每次都重读磁盘即可）。
package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// 聊天附件限制。图片按多模态接口的常见上限收紧，避免一次请求过大。
const (
	MaxChatImageBytes        = 10 << 20 // 单张图片 10 MiB
	MaxChatFileBytes         = 20 << 20 // 单个文件 20 MiB
	MaxChatAttachmentsPerMsg = 6        // 每条消息最多 6 个附件
	MaxChatTextInlineBytes   = 64 << 10 // 文本附件内联读取上限
)

// 聊天附件类型（ChatAttachment.Kind 取值）。
const (
	ChatAttachmentImage = "image"
	ChatAttachmentFile  = "file"
)

// ChatAttachment 是一个聊天附件的元数据（对应 ai_messages.attachments_json
// 数组里的一项）。StoredName 是磁盘文件名（uuid+ext），前端凭
// /chat-attachment/<session>/<stored> 回放缩略图。
type ChatAttachment struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	FileName   string `json:"fileName"`
	Mime       string `json:"mime"`
	Size       int64  `json:"size"`
	StoredName string `json:"storedName"`
	Kind       string `json:"kind"` // image / file
	CreatedAt  int64  `json:"createdAt"`
}

// UnmarshalChatAttachments 解析消息的 attachments_json（宽容：非法 JSON /
// 空串返回 nil，缺字段的项按零值保留——展示层只看 fileName/storedName）。
func UnmarshalChatAttachments(raw string) []ChatAttachment {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []ChatAttachment
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// MarshalChatAttachments 附件数组 → JSON（空数组返回空串，落库存 NULL）。
func MarshalChatAttachments(list []ChatAttachment) string {
	if len(list) == 0 {
		return ""
	}
	data, err := json.Marshal(list)
	if err != nil {
		return ""
	}
	return string(data)
}

// chatDir 推导并缓存数据库文件配套的聊天附件目录（PRAGMA 只读一次；
// 与 imagesDir/filesDir 同一套推导方式，GUI/MCP 对同一库得同一目录）。
func (r *TaskRepo) chatDir() (string, error) {
	r.chatOnce.Do(func() {
		var file string
		rows, err := r.db.Query("PRAGMA database_list")
		if err == nil {
			for rows.Next() {
				var seq int
				var name, f string
				if err := rows.Scan(&seq, &name, &f); err == nil && name == "main" {
					file = f
				}
			}
			rows.Close()
		}
		if file == "" {
			r.chatErr = fmt.Errorf("数据库未关联文件（内存库等），聊天附件功能不可用")
			return
		}
		r.chatDirPath = filepath.Join(filepath.Dir(file), "chat")
	})
	return r.chatDirPath, r.chatErr
}

// ChatDirFor 给出某数据库文件配套的聊天附件目录（测试与文档用）。
func ChatDirFor(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "chat")
}

// sniffChatImage 识别可发给多模态接口的图片格式（png/jpeg/gif/webp）。
func sniffChatImage(data []byte) (mime string, ext string, ok bool) {
	switch kind := http.DetectContentType(data); kind {
	case "image/png":
		return kind, ".png", true
	case "image/jpeg":
		return kind, ".jpg", true
	case "image/gif":
		return kind, ".gif", true
	case "image/webp":
		return kind, ".webp", true
	default:
		return "", "", false
	}
}

// safeExt 从文件名取扩展名（小写、仅字母数字、限长），非法返回空串。
func safeExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 2 || len(ext) > 10 || ext == "." {
		return ""
	}
	for _, c := range ext[1:] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return ext
}

// AddChatAttachmentBytes 把内存字节存为一个聊天附件（粘贴 / 浏览器文件走这里）。
// 图片按嗅探结果定 Kind，其余一律 file（文本与否只影响请求构造，不影响存储）。
func (r *TaskRepo) AddChatAttachmentBytes(sessionID, name string, data []byte) (*ChatAttachment, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("文件为空")
	}
	if strings.TrimSpace(name) == "" {
		name = "附件"
	}
	if _, err := r.GetSession(sessionID); err != nil {
		return nil, err
	}
	att := &ChatAttachment{
		ID:        uuid.Must(uuid.NewV7()).String(),
		SessionID: sessionID,
		FileName:  filepath.Base(name),
		Size:      int64(len(data)),
		Kind:      ChatAttachmentFile,
	}
	ext := safeExt(name)
	if mime, imageExt, ok := sniffChatImage(data); ok {
		if len(data) > MaxChatImageBytes {
			return nil, fmt.Errorf("图片超过 %d MiB 上限", MaxChatImageBytes>>20)
		}
		att.Mime, att.Kind, ext = mime, ChatAttachmentImage, imageExt
	} else {
		if len(data) > MaxChatFileBytes {
			return nil, fmt.Errorf("文件超过 %d MiB 上限", MaxChatFileBytes>>20)
		}
		att.Mime = http.DetectContentType(data)
	}
	att.StoredName = att.ID + ext
	att.CreatedAt = time.Now().UnixMilli()

	dir, err := r.chatDir()
	if err != nil {
		return nil, err
	}
	target := filepath.Join(dir, sessionID)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return nil, fmt.Errorf("创建聊天附件目录失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(target, att.StoredName), data, 0o644); err != nil {
		return nil, fmt.Errorf("写入聊天附件失败: %w", err)
	}
	return att, nil
}

// AddChatAttachmentFromPath 从磁盘路径存为一个聊天附件（系统文件选择器 /
// 原生拖放走这里：WebView 里拿不到 File 内容，只能按路径交给 Go 读）。
func (r *TaskRepo) AddChatAttachmentFromPath(sessionID, path string) (*ChatAttachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("文件不存在: %w", err)
		}
		return nil, fmt.Errorf("读取文件失败: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("只能附加文件，收到目录 %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取文件失败: %w", err)
	}
	return r.AddChatAttachmentBytes(sessionID, filepath.Base(path), data)
}

// ChatAttachmentPath 附件文件的磁盘路径（路由回放 / 请求构造读取用）。
func (r *TaskRepo) ChatAttachmentPath(sessionID, storedName string) (string, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(storedName) == "" {
		return "", fmt.Errorf("附件路径参数不完整")
	}
	if storedName != filepath.Base(storedName) || strings.Contains(storedName, "..") {
		return "", fmt.Errorf("非法的附件文件名")
	}
	dir, err := r.chatDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, sessionID, storedName), nil
}

// IsTextAttachment 判断附件是否按文本内联：mime 为 text/*，或扩展名在白名单。
func IsTextAttachment(name, mime string) bool {
	if strings.HasPrefix(mime, "text/") {
		return true
	}
	switch safeExt(name) {
	case ".txt", ".md", ".markdown", ".json", ".jsonc", ".csv", ".tsv", ".log",
		".go", ".py", ".ts", ".js", ".tsx", ".jsx", ".vue", ".css", ".scss",
		".html", ".htm", ".xml", ".yaml", ".yml", ".toml", ".ini", ".sql",
		".sh", ".bat", ".cmd", ".ps1", ".c", ".h", ".cpp", ".hpp", ".rs",
		".java", ".kt", ".rb", ".php", ".diff", ".patch":
		return true
	}
	return false
}

// ReadChatAttachmentText 读取文本附件正文：合法 UTF-8 原样返回（剥 BOM）；
// 否则按 GBK 解码（中文 Windows 的默认编码，如 cmd 重定向出的日志）；
// 可打印率过低（<NUL/控制符过滤后的两成）视为二进制返回空串。
func (r *TaskRepo) ReadChatAttachmentText(sessionID string, att ChatAttachment) (string, error) {
	path, err := r.ChatAttachmentPath(sessionID, att.StoredName)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(data) > MaxChatTextInlineBytes {
		data = data[:MaxChatTextInlineBytes]
	}
	text, ok := decodeTextBytes(data)
	if !ok {
		return "", nil
	}
	return text, nil
}

// decodeTextBytes 把文件字节解码为文本：合法 UTF-8 原样返回（剥 BOM）；
// 否则按 GBK 解码（中文 Windows 的默认编码）；可打印率过低（looksTextual）
// 视为二进制。返回 ok=false 表示无法按文本解码。聊天附件与笔记共用。
func decodeTextBytes(data []byte) (string, bool) {
	// 空内容是合法文本（新建的空笔记 / 空附件），不能落入 looksTextual 的二分闸门。
	if len(data) == 0 {
		return "", true
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var text string
	switch {
	case utf8.Valid(data):
		text = string(data)
	default:
		decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(data)
		if err != nil || !utf8.Valid(decoded) {
			return "", false
		}
		text = string(decoded)
	}
	if !looksTextual(text) {
		return "", false
	}
	return text, true
}

// looksTextual 粗判解码结果是否像文本：NUL 与控制符（\n\r\t 除外）占比超过
// 两成即判为二进制。二进制数据即使被 GBK 硬解也满是 NUL/控制位，文本文件
// 几乎不含——这是「读文本」路径的兜底闸门（错判只会少内联，不影响存储）。
func looksTextual(s string) bool {
	if s == "" {
		return false
	}
	bad := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 || (c < 0x20 && c != '\n' && c != '\r' && c != '\t') {
			bad++
		}
	}
	return bad*5 <= len(s) // bad ≤ 20%
}

// ReadChatAttachmentBytes 读取附件原始字节（图片转多模态内容用）。
func (r *TaskRepo) ReadChatAttachmentBytes(sessionID string, att ChatAttachment) ([]byte, error) {
	path, err := r.ChatAttachmentPath(sessionID, att.StoredName)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// RemoveChatSessionFiles 删除会话的附件目录（删会话时调用；幂等，目录不存在
// 视为成功）。只删 chat/<sessionID>/ 一层，不触碰其它会话。
func (r *TaskRepo) RemoveChatSessionFiles(sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	dir, err := r.chatDir()
	if err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(dir, sessionID)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除聊天附件目录失败: %w", err)
	}
	return nil
}

// GetSession 读取单个会话（附件写入前校验会话存在）。
func (r *TaskRepo) GetSession(id string) (*AISession, error) {
	var s AISession
	err := r.db.QueryRow(
		`SELECT id, title, created_at, updated_at FROM ai_sessions WHERE id = ?`, id,
	).Scan(&s.ID, &s.Title, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("未找到 AI 会话 %s", id)
	}
	if err != nil {
		return nil, fmt.Errorf("查询 AI 会话失败: %w", err)
	}
	return &s, nil
}
