package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var stateStore *StateStore
var authCfg AuthConfig

// 章节数缓存：/v1/books 列表会为每本书解析整个 EPUB 数章节，
// 书多时每次列表都全量解析一遍。按「路径 + 修改时间 + 大小」缓存，
// 文件被替换后自动失效（书库本身仍是启动时扫描，新增书需重启）。
type chapterCountEntry struct {
	modTimeNS int64
	size      int64
	count     int
}

var (
	chapterCountMu    sync.Mutex
	chapterCountCache = map[string]chapterCountEntry{}
)

func epubChapterCount(b *Book) int {
	st, err := os.Stat(b.Path)
	if err != nil {
		return 0
	}
	key := b.Path
	chapterCountMu.Lock()
	e, ok := chapterCountCache[key]
	chapterCountMu.Unlock()
	if ok && e.modTimeNS == st.ModTime().UnixNano() && e.size == st.Size() {
		return e.count
	}
	n := 0
	if cs, err := buildEPUBChapters(b.Path); err == nil {
		n = len(cs)
	}
	chapterCountMu.Lock()
	chapterCountCache[key] = chapterCountEntry{st.ModTime().UnixNano(), st.Size(), n}
	chapterCountMu.Unlock()
	return n
}

type v1Book struct {
	ID           int      `json:"id"`
	StableID     string   `json:"stable_id"`
	Title        string   `json:"title"`
	Author       string   `json:"author"`
	Authors      []string `json:"authors"`
	Description  string   `json:"description"`
	Cover        string   `json:"cover"`
	Format       string   `json:"format"`
	Formats      []string `json:"formats"`
	Language     string   `json:"language"`
	Pubdate      string   `json:"pubdate"`
	Readable     bool     `json:"readable"`
	ChapterCount int      `json:"chapter_count"`
}

func toV1Book(b *Book) v1Book {
	chapters := 0
	if b.Format == "txt" && b.Txt != nil {
		chapters = len(b.Txt.Content)
	}
	if b.Format == "epub" {
		chapters = epubChapterCount(b)
	}
	return v1Book{
		ID: b.ID, StableID: stableID(b), Title: b.Title,
		Author: b.Author, Authors: b.Authors, Description: b.Comments,
		Cover:  "/v1/books/" + stableID(b) + "/cover",
		Format: b.Format, Formats: b.AvailableFormats, Language: b.Language,
		Pubdate: b.Pubdate, Readable: b.OnlineReadable, ChapterCount: chapters,
	}
}

func findByStable(sid string) *Book {
	for _, b := range store.Books {
		if stableID(b) == sid {
			return b
		}
	}
	for _, b := range store.Books {
		if legacyStableID(b.Path) == sid {
			return b
		}
	}
	if fresh := resolveAlias(sid); fresh != "" {
		for _, b := range store.Books {
			if stableID(b) == fresh {
				return b
			}
		}
	}
	return nil
}

func handleV1Books(w http.ResponseWriter, r *http.Request) {
	page, size := pageArgs(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	matched := make([]*Book, 0, len(store.Books))
	for _, b := range store.Books {
		if q == "" || strings.Contains(strings.ToLower(b.Title+b.Author+b.Tag+b.Comments), q) {
			matched = append(matched, b)
		}
	}
	total := len(matched)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	items := make([]v1Book, 0, end-start)
	for _, b := range matched[start:end] {
		items = append(items, toV1Book(b))
	}
	apiOK(w, map[string]interface{}{
		"items": items, "total": total, "page": page, "size": size,
	})
}

func v1BookParam(r *http.Request, path string) string {
	return strings.Trim(strings.TrimPrefix(r.URL.Path, path), "/")
}

func handleV1Book(w http.ResponseWriter, r *http.Request) {
	sid := v1BookParam(r, "/v1/books/")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	apiOK(w, map[string]interface{}{"book": toV1Book(b)})
}

func handleV1Cover(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/cover")
	b := findByStable(sid)
	if b == nil {
		http.NotFound(w, r)
		return
	}
	writeBookCover(w, b)
}

func handleV1Chapters(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/chapters")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	type item struct {
		Index int    `json:"index"`
		Title string `json:"title"`
		Chars int    `json:"chars"`
	}
	out := make([]item, 0)
	if b.Format == "epub" {
		cs, err := buildEPUBChapters(b.Path)
		if err != nil {
			apiErr(w, 500, "book.parse_failed", err.Error())
			return
		}
		for _, c := range cs {
			out = append(out, item{Index: c.Index, Title: c.Title, Chars: len([]rune(c.Text))})
		}
	} else if b.Txt != nil {
		for i, c := range b.Txt.Content {
			chars := c.End - c.Start
			if chars < 0 {
				chars = 0
			}
			out = append(out, item{Index: i, Title: c.Title, Chars: chars})
		}
	}
	apiOK(w, map[string]interface{}{
		"book_id": sid, "format": b.Format, "chapters": out, "total": len(out),
	})
}

func handleV1Content(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/content")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	chapter := intArg(r, "chapter", 0)
	if b.Format == "epub" {
		cs, err := buildEPUBChapters(b.Path)
		if err != nil || chapter >= len(cs) {
			apiErr(w, http.StatusBadRequest, "chapter.invalid", "章节不存在")
			return
		}
		apiOK(w, map[string]interface{}{
			"book_id": sid, "format": "epub", "chapter": chapter,
			"title": cs[chapter].Title, "text": cs[chapter].Text,
			"blocks": cs[chapter].Blocks,
			"prev":   chapter - 1, "next": chapter + 1, "total": len(cs),
		})
		return
	}
	if b.Txt == nil || chapter >= len(b.Txt.Content) {
		apiErr(w, http.StatusBadRequest, "chapter.invalid", "章节不存在")
		return
	}
	c := b.Txt.Content[chapter]
	text := txtPlain(b.Txt, c.Start, c.End)
	apiOK(w, map[string]interface{}{
		"book_id": sid, "format": "txt", "chapter": chapter,
		"title": c.Title, "text": text,
		"blocks": []EpubBlock{{Type: "text", Text: text}},
		"prev":   chapter - 1, "next": chapter + 1, "total": len(b.Txt.Content),
	})
}

func txtPlain(info *TxtInfo, start, end int) string {
	raw := []byte(info.Text)
	if start < 0 {
		start = 0
	}
	if start > len(raw) {
		start = len(raw)
	}
	if end < 0 || end > len(raw) {
		end = len(raw)
	}
	if end < start {
		end = start
	}
	s := string(raw[start:end])
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", "    ")
	if !utf8Valid(s) {
		s = toValidUTF8(s)
	}
	return strings.TrimSpace(s)
}

func handleV1Me(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	apiOK(w, map[string]interface{}{
		"user_id": u.UserID, "username": u.Username, "roles": u.Roles,
		"progress": stateStore.AllProgress(u.UserID),
		"shelf":    stateStore.Shelf(u.UserID),
	})
}

// validAssetPath 只放行 EPUB 内的图片路径：拒绝上跳、绝对路径和非图片扩展名。
func validAssetPath(p string) bool {
	if p == "" || strings.Contains(p, "..") || strings.HasPrefix(p, "/") ||
		strings.ContainsRune(p, '\\') || strings.HasPrefix(p, ".") {
		return false
	}
	return imageExts[strings.ToLower(path.Ext(p))]
}

// handleV1Asset 从 EPUB 里取出正文插图（章节 blocks 里 src 字段指向的路径）。
// 客户端用 Chord 反代带 token 取，不直接暴露书库。
func handleV1Asset(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/asset")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	inner := r.URL.Query().Get("path")
	if !validAssetPath(inner) {
		apiErr(w, http.StatusBadRequest, "asset.invalid", "图片路径不合法")
		return
	}
	data, ok := readEPUBFile(b.Path, inner)
	if !ok || len(data) == 0 {
		apiErr(w, http.StatusNotFound, "asset.not_found", "图片不存在")
		return
	}
	w.Header().Set("Content-Type", coverContentType(inner))
	// 同一本书的图片内容不会变（换书 = 换 stable_id），可以放心缓存一天
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func handleV1Progress(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		u := currentUser(r)
		sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/progress")
		p, ok := stateStore.GetProgress(u.UserID, sid)
		if !ok {
			apiOK(w, map[string]interface{}{"progress": nil})
			return
		}
		apiOK(w, map[string]interface{}{"progress": p})
		return
	}
	u := currentUser(r)
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/progress")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	var body struct {
		Chapter int     `json:"chapter"`
		Offset  int     `json:"offset"`
		Percent float64 `json:"percent"`
		Status  string  `json:"status"`
	}
	if err := decodeJSON(r.Body, &body); err != nil {
		apiErr(w, http.StatusBadRequest, "params.invalid", err.Error())
		return
	}
	if body.Status == "" {
		body.Status = "reading"
	}
	p := Progress{
		BookID: sid, Chapter: body.Chapter, Offset: body.Offset,
		Percent: body.Percent, Status: body.Status,
	}
	p.UpdatedAt = time.Now().UTC()
	if err := stateStore.SetProgress(u.UserID, p); err != nil {
		apiErr(w, 500, "state.save_failed", err.Error())
		return
	}
	stateStore.emit("progress", u.UserID, sid, map[string]interface{}{
		"chapter": body.Chapter, "percent": body.Percent, "status": body.Status,
		"title": b.Title,
	})
	if body.Status == "finished" {
		stateStore.emit("finished", u.UserID, sid, map[string]interface{}{"title": b.Title})
	}
	apiOK(w, map[string]interface{}{"progress": p})
}

func handleV1Shelf(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sid := strings.Trim(v1BookParam(r, "/v1/me/shelf"), "/")
	add := r.Method == http.MethodPost
	in, err := stateStore.ToggleShelf(u.UserID, sid, add)
	if err != nil {
		apiErr(w, 500, "state.save_failed", err.Error())
		return
	}
	stateStore.emit("shelf", u.UserID, sid, map[string]interface{}{"in_shelf": in})
	apiOK(w, map[string]interface{}{"book_id": sid, "in_shelf": in})
}

func handleV1Leaderboard(w http.ResponseWriter, r *http.Request) {
	apiOK(w, map[string]interface{}{"rows": stateStore.Leaderboard()})
}

func handleV1Hooks(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		apiOK(w, map[string]interface{}{"hooks": stateStore.Hooks()})
		return
	}
	if r.Method == http.MethodDelete {
		url := r.URL.Query().Get("url")
		if err := stateStore.RemoveHook(url); err != nil {
			apiErr(w, 500, "state.save_failed", err.Error())
			return
		}
		apiOK(w, map[string]interface{}{"removed": url})
		return
	}
	var h Hook
	if err := decodeJSON(r.Body, &h); err != nil {
		apiErr(w, http.StatusBadRequest, "params.invalid", err.Error())
		return
	}
	if h.URL == "" {
		apiErr(w, http.StatusBadRequest, "params.invalid", "url required")
		return
	}
	if len(h.Events) == 0 {
		h.Events = []string{"*"}
	}
	if err := stateStore.RegisterHook(h); err != nil {
		apiErr(w, 500, "state.save_failed", err.Error())
		return
	}
	apiOK(w, map[string]interface{}{"hook": h})
}

func handleV1Raw(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSuffix(v1BookParam(r, "/v1/books/"), "/raw")
	b := findByStable(sid)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	f, err := os.Open(b.Path)
	if err != nil {
		apiErr(w, 500, "file.open_failed", err.Error())
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	_, _ = io.Copy(w, f)
}

func decodeJSON(r io.Reader, v interface{}) error {
	dec := json.NewDecoder(r)
	return dec.Decode(v)
}

func utf8Valid(s string) bool     { return utf8.ValidString(s) }
func toValidUTF8(s string) string { return strings.ToValidUTF8(s, "") }
