package update

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// progressEvery 下载进度回调的字节粒度（约 64KB 一次，避免高频事件刷爆前端）。
const progressEvery = 64 * 1024

// Download 流式下载 url 到 destPath：先写 <dest>.part、成功后原子改名，
// 失败不留半成品。onProgress 约每 64KB 回调一次 (received, total)，
// total 未知（无 Content-Length）时为 0；结束必报终值。
func Download(ctx context.Context, client *http.Client, url, destPath string, onProgress func(received, total int64)) error {
	if client == nil {
		client = defaultHTTPClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("下载更新失败: %w", err)
	}
	req.Header.Set("User-Agent", "todo-mcp-updater")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载更新失败（网络不可达）: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新失败: HTTP %d", resp.StatusCode)
	}

	partPath := destPath + ".part"
	f, err := os.Create(partPath)
	if err != nil {
		return fmt.Errorf("下载更新失败（无法创建临时文件）: %w", err)
	}
	total := resp.ContentLength
	var received, lastEmit int64
	buf := make([]byte, progressEvery)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(partPath)
				return fmt.Errorf("下载更新失败（写入磁盘）: %w", werr)
			}
			received += int64(n)
			if onProgress != nil && received-lastEmit >= progressEvery {
				lastEmit = received
				onProgress(received, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(partPath)
			return fmt.Errorf("下载更新失败（连接中断）: %w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(partPath)
		return fmt.Errorf("下载更新失败（关闭文件）: %w", err)
	}
	if onProgress != nil {
		onProgress(received, total)
	}
	if err := os.Rename(partPath, destPath); err != nil {
		os.Remove(partPath)
		return fmt.Errorf("下载更新失败（落盘）: %w", err)
	}
	return nil
}

// ExtractExeFromZip 从 zipPath 中取出文件名为 name 的条目写到 destPath。
// 允许条目在任意子目录（release 包内是根目录，防御式按文件名匹配）。
func ExtractExeFromZip(zipPath, name, destPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开更新包失败: %w", err)
	}
	defer zr.Close()

	var entry *zip.File
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() && filepath.Base(f.Name) == name {
			entry = f
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("更新包内未找到 %s", name)
	}
	rc, err := entry.Open()
	if err != nil {
		return fmt.Errorf("读取更新包失败: %w", err)
	}
	defer rc.Close()

	tmpPath := destPath + ".tmp"
	out, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	return nil
}
