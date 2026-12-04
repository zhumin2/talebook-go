package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// 书库管理：导入 / 删除 / 重新扫描。
//
// 书库是以「扫描目录」为唯一事实来源（store.Scan），所以这三件事都落到文件上：
// 导入 = 存进 Root 再扫一遍；删除 = 删文件再扫一遍；重扫 = 直接扫。
// 单本书的 stable_id 由路径/内容决定（见 stableID），重新扫描不会改变它。

const (
	maxImportBytes = 200 << 20 // 单本上限 200MB（扫描版 PDF 转的 EPUB 可能很大）
	importField    = "file"
)

// safeBookFilename 只保留文件名本身，去掉路径分隔符与控制字符，扩展名必须是 epub/txt。
func safeBookFilename(name string) (string, bool) {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(name))
	// 只有扩展名（如 ".epub"）不算有效文件名
	if strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name))) == "" {
		return "", false
	}
	switch ext {
	case ".epub", ".txt":
		return name, true
	default:
		return "", false
	}
}

// uniquePath 目标已存在时改成 name-1.epub、name-2.epub…，避免覆盖别人的书。
func uniquePath(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	p := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, base+"-"+itoa(i)+ext)
	}
}

// handleV1Import 接收 multipart 上传，存进书库目录后重新扫描，返回新书。
func handleV1Import(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method.not_allowed", "只支持 POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes+8<<20)
	file, header, err := r.FormFile(importField)
	if err != nil {
		apiErr(w, http.StatusBadRequest, "import.invalid", "缺少文件字段 file："+err.Error())
		return
	}
	defer file.Close()
	name, ok := safeBookFilename(header.Filename)
	if !ok {
		apiErr(w, http.StatusBadRequest, "import.bad_type", "只支持 .epub / .txt")
		return
	}
	dst := uniquePath(store.Root, name)
	out, err := os.Create(dst)
	if err != nil {
		apiErr(w, 500, "import.save_failed", err.Error())
		return
	}
	n, err := io.Copy(out, file)
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(dst)
		apiErr(w, 500, "import.save_failed", "写入失败")
		return
	}
	if n == 0 {
		_ = os.Remove(dst)
		apiErr(w, http.StatusBadRequest, "import.empty", "文件是空的")
		return
	}
	// EPUB 至少得是个 zip（PK\x03\x04）：不当的文件留在书库里会让每次扫描都报错
	if strings.HasSuffix(strings.ToLower(dst), ".epub") && !looksLikeZip(dst) {
		_ = os.Remove(dst)
		apiErr(w, http.StatusBadRequest, "import.not_epub", "不是有效的 EPUB（zip）文件")
		return
	}
	if err := store.Scan(); err != nil {
		apiErr(w, 500, "import.scan_failed", err.Error())
		return
	}
	for _, b := range store.Books {
		if b.Path == dst {
			apiOK(w, map[string]interface{}{"book": toV1Book(b)})
			return
		}
	}
	apiErr(w, 500, "import.not_indexed", "文件已保存但没有被索引")
}

func looksLikeZip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return head[0] == 'P' && head[1] == 'K' && head[2] == 3 && head[3] == 4
}

// handleV1Delete 删掉一本书的文件并重新扫描。
func handleV1Delete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method.not_allowed", "只支持 DELETE")
		return
	}
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/delete")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	path := b.Path
	if path == "" || !strings.HasPrefix(path, store.Root) {
		apiErr(w, 500, "delete.unsafe", "书籍路径不在书库目录内")
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		apiErr(w, 500, "delete.failed", err.Error())
		return
	}
	if err := store.Scan(); err != nil {
		apiErr(w, 500, "delete.scan_failed", err.Error())
		return
	}
	apiOK(w, map[string]interface{}{"deleted": sid})
}

// handleV1Rescan 重新扫描书库目录（手动放书进去后不必重启服务）。
func handleV1Rescan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method.not_allowed", "只支持 POST")
		return
	}
	if err := store.Scan(); err != nil {
		apiErr(w, 500, "rescan.failed", err.Error())
		return
	}
	apiOK(w, map[string]interface{}{"total": len(store.Books)})
}
