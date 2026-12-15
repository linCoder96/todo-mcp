// 聊天附件存储（2026-12-15 v18）测试：临时库 + 临时目录，不碰真实数据。
package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatAttachmentRoundTrip(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "todo.db")
	db, err := OpenAt(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)
	session, err := repo.CreateSession("")
	if err != nil {
		t.Fatal(err)
	}

	// 图片按字节（粘贴场景）：嗅探成 image，扩展名按图片格式归一
	pngBytes, err := os.ReadFile(testPNG(t, t.TempDir(), "截图.png"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := repo.AddChatAttachmentBytes(session.ID, "截图.png", pngBytes)
	if err != nil {
		t.Fatalf("添加图片附件失败: %v", err)
	}
	if img.Kind != ChatAttachmentImage || img.Mime != "image/png" || !strings.HasSuffix(img.StoredName, ".png") {
		t.Fatalf("图片附件元数据异常: %+v", img)
	}
	readBack, err := repo.ReadChatAttachmentBytes(session.ID, *img)
	if err != nil || len(readBack) != len(pngBytes) {
		t.Fatalf("图片读回失败: %v (%d/%d)", err, len(readBack), len(pngBytes))
	}

	// 文本文件按路径（系统选择器/拖拽场景）：内容内联可读
	srcDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "说明.md")
	if err := os.WriteFile(srcPath, []byte("# 标题\n正文"), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := repo.AddChatAttachmentFromPath(session.ID, srcPath)
	if err != nil {
		t.Fatalf("按路径添加附件失败: %v", err)
	}
	if file.Kind != ChatAttachmentFile || file.FileName != "说明.md" {
		t.Fatalf("文件附件元数据异常: %+v", file)
	}
	if !IsTextAttachment(file.FileName, file.Mime) {
		t.Fatalf("md 应识别为文本附件: %+v", file)
	}
	text, err := repo.ReadChatAttachmentText(session.ID, *file)
	if err != nil || !strings.Contains(text, "正文") {
		t.Fatalf("文本附件读取失败: %v %q", err, text)
	}

	// 元数据随消息落库并读回
	raw := MarshalChatAttachments([]ChatAttachment{*img, *file})
	if _, err := repo.AppendMessage(session.ID, AIMessageInput{
		Role: AIRoleUser, Content: "看看这两个", AttachmentsJSON: raw,
	}); err != nil {
		t.Fatalf("追加带附件消息失败: %v", err)
	}
	msgs, err := repo.ListMessages(session.ID)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("读回消息失败: %v %+v", err, msgs)
	}
	parsed := UnmarshalChatAttachments(msgs[0].AttachmentsJSON)
	if len(parsed) != 2 || parsed[0].StoredName != img.StoredName || parsed[1].FileName != "说明.md" {
		t.Fatalf("attachments_json 往返异常: %+v", parsed)
	}
	if !strings.Contains(msgs[0].AttachmentsJSON, img.ID) {
		t.Fatalf("attachments_json 缺少附件 id: %s", msgs[0].AttachmentsJSON)
	}
}

func TestChatAttachmentValidation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "todo.db")
	db, err := OpenAt(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)
	session, _ := repo.CreateSession("")

	// 空字节 / 空文件名兜底 / 不存在的会话
	if _, err := repo.AddChatAttachmentBytes(session.ID, "a.txt", nil); err == nil {
		t.Fatalf("空文件应报错")
	}
	att, err := repo.AddChatAttachmentBytes(session.ID, "  ", []byte("hi"))
	if err != nil || att.FileName == "" {
		t.Fatalf("空文件名应兜底非空: %v %+v", err, att)
	}
	if _, err := repo.AddChatAttachmentBytes("不存在", "a.txt", []byte("hi")); err == nil {
		t.Fatalf("不存在的会话应报错")
	}
	if _, err := repo.AddChatAttachmentFromPath(session.ID, filepath.Join(t.TempDir(), "无此文件.txt")); err == nil {
		t.Fatalf("不存在的文件应报错")
	}
	if _, err := repo.AddChatAttachmentFromPath(session.ID, t.TempDir()); err == nil {
		t.Fatalf("目录应报错")
	}

	// 路径穿越与非法 stored name 拒绝
	if _, err := repo.ChatAttachmentPath(session.ID, "../escape.png"); err == nil {
		t.Fatalf("路径穿越应拒绝")
	}
	if _, err := repo.ChatAttachmentPath(session.ID, ""); err == nil {
		t.Fatalf("空 stored name 应拒绝")
	}
	if _, err := repo.ChatAttachmentPath(session.ID, filepath.Join("sub", "a.png")); err == nil {
		t.Fatalf("带目录的 stored name 应拒绝")
	}
}

func TestChatAttachmentDeleteSessionCleansFiles(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "todo.db")
	db, err := OpenAt(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)
	session, _ := repo.CreateSession("")

	att, err := repo.AddChatAttachmentBytes(session.ID, "a.txt", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := repo.ChatAttachmentPath(session.ID, att.StoredName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("附件文件应存在: %v", err)
	}

	if err := repo.DeleteSession(session.ID); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("删会话后附件文件应被清理: %v", err)
	}
	// 幂等：重复清理不报错
	if err := repo.RemoveChatSessionFiles(session.ID); err != nil {
		t.Fatalf("重复清理应幂等: %v", err)
	}
}

// TestChatAttachmentTextEncodings：UTF-8 带 BOM 剥离、GBK 兜底解码、二进制返回空。
func TestChatAttachmentTextEncodings(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "todo.db")
	db, err := OpenAt(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewTaskRepo(db)
	session, _ := repo.CreateSession("")

	// GBK 编码的中文（0xD6 0xD0 = 中）
	gbk, err := repo.AddChatAttachmentBytes(session.ID, "gbk.txt", []byte{0xD6, 0xD0, 0xCE, 0xC4})
	if err != nil {
		t.Fatal(err)
	}
	text, err := repo.ReadChatAttachmentText(session.ID, *gbk)
	if err != nil || text != "中文" {
		t.Fatalf("GBK 解码异常: %v %q", err, text)
	}

	// UTF-8 BOM 剥离
	bom := append([]byte{0xEF, 0xBB, 0xBF}, []byte("中文")...)
	utf8Att, err := repo.AddChatAttachmentBytes(session.ID, "bom.txt", bom)
	if err != nil {
		t.Fatal(err)
	}
	text, err = repo.ReadChatAttachmentText(session.ID, *utf8Att)
	if err != nil || text != "中文" {
		t.Fatalf("BOM 剥离异常: %v %q", err, text)
	}

	// 二进制（PNG）按文本读取返回空串（base64 前缀随机、GBK 也常能硬解，
	// 断言不得含任何可打印文本片段）
	pngBytes, err := os.ReadFile(testPNG(t, t.TempDir(), "x.png"))
	if err != nil {
		t.Fatal(err)
	}
	bin, err := repo.AddChatAttachmentBytes(session.ID, "x.bin", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := repo.ReadChatAttachmentText(session.ID, *bin); err != nil || strings.Contains(text, "IDAT") {
		t.Fatalf("二进制应不可按文本读: %v %q", err, text)
	}

	// 文本扩展名白名单
	if !IsTextAttachment("notes.json", "") || IsTextAttachment("photo.png", "image/png") {
		t.Fatalf("文本附件判定异常")
	}
}
