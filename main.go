package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var store *Store

func jsonResp(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	_, _ = w.Write(b)
}

func okResp(w http.ResponseWriter, extra map[string]interface{}) {
	m := map[string]interface{}{"err": "ok"}
	for k, v := range extra {
		m[k] = v
	}
	jsonResp(w, m)
}

func bookList(books []*Book, start, size int) []*Book {
	if start < 0 {
		start = 0
	}
	if size <= 0 {
		size = 60
	}
	end := start + size
	if end > len(books) {
		end = len(books)
	}
	if start > len(books) {
		return []*Book{}
	}
	return books[start:end]
}

func intArg(r *http.Request, name string, def int) int {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func handleUserInfo(w http.ResponseWriter, r *http.Request) {
	b, a, p, t, f := store.Stats()
	okResp(w, map[string]interface{}{
		"sys": map[string]interface{}{
			"title": "TaleBook Go", "books": b, "authors": a, "publishers": p,
			"tags": t, "formats": f, "version": "go-0.1",
			"users": 1, "friends": []interface{}{},
			"show_network_library": false, "opds_enabled": false, "webdav_enabled": false,
			"allow": map[string]bool{"register": false, "download": true, "push": false, "read": true},
		},
		"user": map[string]interface{}{
			"is_login": true, "is_admin": true, "nickname": "本地读者",
			"avatar": "", "extra": map[string]interface{}{}, "kindle_email": "",
		},
	})
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	books := store.Books
	newBooks := bookList(books, 0, 12)
	randomBooks := bookList(books, 0, 8)
	okResp(w, map[string]interface{}{
		"visible_books_count":     len(books),
		"recommendations_enabled": true,
		"random_books_count":      len(randomBooks),
		"new_books_count":         len(newBooks),
		"random_books":            randomBooks,
		"new_books":               newBooks,
	})
}

func handleList(title string, books []*Book) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := intArg(r, "start", 0)
		size := intArg(r, "size", 60)
		okResp(w, map[string]interface{}{
			"title": title,
			"total": len(books),
			"books": bookList(books, start, size),
		})
	}
}

func handleLibrary(w http.ResponseWriter, r *http.Request) {
	start := intArg(r, "start", 0)
	size := intArg(r, "size", 60)
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	_, _ = io.WriteString(w, fmt.Sprintf("{\"err\":\"ok\",\"title\":\"本地书库\",\"total\":%d}\n", len(store.Books)))
	for _, b := range bookList(store.Books, start, size) {
		data, _ := json.Marshal(b)
		_, _ = w.Write(data)
		_, _ = io.WriteString(w, "\n")
	}
}

func handleSearch(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.URL.Query().Get("name"))
	var matched []*Book
	for _, b := range store.Books {
		if name == "" || strings.Contains(strings.ToLower(b.Title+b.Author+b.Tag), name) {
			matched = append(matched, b)
		}
	}
	start := intArg(r, "start", 0)
	size := intArg(r, "size", 60)
	okResp(w, map[string]interface{}{
		"title": "搜索：" + r.URL.Query().Get("name"),
		"total": len(matched),
		"books": bookList(matched, start, size),
	})
}

func handleBook(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/book/"), ".json")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		okResp(w, map[string]interface{}{"err": "params.book.invalid"})
		return
	}
	b := store.Get(id)
	if b == nil {
		okResp(w, map[string]interface{}{"err": "params.book.invalid", "msg": "书籍不存在"})
		return
	}
	okResp(w, map[string]interface{}{"book": b})
}

func writeBookCover(w http.ResponseWriter, b *Book) {
	if b != nil && b.CoverPath != "" {
		data, ok := readEPUBFile(b.Path, b.CoverPath)
		if ok && len(data) > 0 {
			contentType := coverContentType(b.CoverPath)
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(data)
			return
		}
	}
	writePlaceholderCover(w, b)
}

func coverContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	default:
		if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); ct != "" {
			return ct
		}
		return "application/octet-stream"
	}
}

func handleCover(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Path
	for _, prefix := range []string{"/get/cover/", "/get/thumb_60x80/"} {
		if strings.HasPrefix(idStr, prefix) {
			idStr = strings.TrimSuffix(strings.TrimPrefix(idStr, prefix), ".jpg")
			break
		}
	}
	if id, err := strconv.Atoi(idStr); err == nil {
		writeBookCover(w, store.Get(id))
		return
	}
	writeBookCover(w, nil)
}

func mustInt(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func handleThumb(w http.ResponseWriter, r *http.Request) {
	handleCover(w, r)
}

func handleRead(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/read/")
	id := mustInt(idStr)
	b := store.Get(id)
	if b == nil {
		http.NotFound(w, r)
		return
	}
	if b.Format == "txt" {
		http.Redirect(w, r, fmt.Sprintf("/book/%d/readtxt", id), http.StatusFound)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/readest/talebook-launch.html?bookId=%d", id), http.StatusFound)
}

func handleBootstrap(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSuffix(r.URL.Path, "/reader-bootstrap")
	idStr = strings.TrimPrefix(idStr, "/api/book/")
	id := mustInt(idStr)
	b := store.Get(id)
	if b == nil || b.Format != "epub" {
		okResp(w, map[string]interface{}{"err": "params.book.invalid", "msg": "仅 EPUB 支持阅读器"})
		return
	}
	url := fmt.Sprintf("/read/resource/%d.epub?revision=%s", id, b.Revision)
	okResp(w, map[string]interface{}{
		"schema": "talebook.reader.bootstrap.v1",
		"engine": "readest",
		"book":   map[string]interface{}{"id": id, "title": b.Title, "format": "epub", "revision": b.Revision},
		"resource": map[string]interface{}{
			"kind": "authorized-epub-url", "url": url,
			"mime": "application/epub+zip", "range": true,
		},
		"navigation": map[string]interface{}{
			"back":     fmt.Sprintf("/book/%d", id),
			"fallback": fmt.Sprintf("/read/%d?reader=candle", id),
		},
		"capabilities": map[string]interface{}{
			"readerCore": true, "navigation": true, "tableOfContents": true,
			"serverProgress": false, "kosync": false, "annotations": false,
		},
	})
}

func handleResource(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/read/resource/")
	idStr = strings.TrimSuffix(idStr, ".epub")
	b := store.Get(mustInt(idStr))
	if b == nil || b.Format != "epub" {
		http.NotFound(w, r)
		return
	}
	revision := r.URL.Query().Get("revision")
	if revision != "" && revision != b.Revision {
		http.Error(w, "revision mismatch", http.StatusConflict)
		return
	}
	data, err := os.ReadFile(b.Path)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	etag := `"` + b.Revision + `"`
	w.Header().Set("Content-Type", "application/epub+zip")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, b.Format+"_"+idStr+".epub", time.Time{}, bytes.NewReader(data))
}

func handleTxtInit(w http.ResponseWriter, r *http.Request) {
	id := intArg(r, "id", 0)
	b := store.Get(id)
	if b == nil || b.Txt == nil {
		okResp(w, map[string]interface{}{"msg": "未解析"})
		return
	}
	okResp(w, map[string]interface{}{
		"msg": "已解析",
		"data": map[string]interface{}{
			"content": b.Txt.Content, "encoding": b.Txt.Encoding, "name": b.Txt.Name,
		},
	})
}

func handleTxtRead(w http.ResponseWriter, r *http.Request) {
	id := intArg(r, "id", 0)
	b := store.Get(id)
	if b == nil || b.Txt == nil {
		okResp(w, map[string]interface{}{"err": "format error", "msg": "非txt书籍"})
		return
	}
	start := intArg(r, "start", 0)
	end := intArg(r, "end", -1)
	okResp(w, map[string]interface{}{"content": txtContent(b.Txt, start, end)})
}

func main() {
	root := flag.String("books", "", "书库目录（含 epub/txt）")
	addr := flag.String("addr", ":8081", "监听地址")
	flag.Parse()
	if *root == "" {
		if env := os.Getenv("TALEBOOK_GO_BOOKS"); env != "" {
			*root = env
		} else {
			*root = "./books"
		}
	}
	var err error
	store, err = NewStore(*root)
	if err != nil {
		log.Fatal(err)
	}
	authCfg = loadAuthConfig()
	statePath := os.Getenv("TALEBOOK_STATE_FILE")
	if statePath == "" {
		statePath = filepath.Join(filepath.Dir(store.Root), "talebook-state.json")
	}
	stateStore, err = NewStateStore(statePath)
	if err != nil {
		log.Fatal(err)
	}
	if err := assignPersistentIDs(store, stateStore); err != nil {
		log.Fatal(err)
	}
	log.Printf("Talebook-Go: %d books from %s; state=%s", len(store.Books), store.Root, statePath)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/info", handleUserInfo)
	mux.HandleFunc("/api/user/sign_in", handleSignIn)
	mux.HandleFunc("/api/user/sign_out", handleSignOut)
	mux.HandleFunc("/api/welcome", handleWelcome)
	mux.HandleFunc("/api/captcha/config", handleCaptchaConfig)
	mux.HandleFunc("/api/captcha/image", handleCaptchaImage)
	mux.HandleFunc("/api/captcha/web_code", unsupportedAPI)
	mux.HandleFunc("/api/user/sign_up", unsupportedAPI)
	mux.HandleFunc("/api/user/reset", unsupportedAPI)
	mux.HandleFunc("/api/reading/", unsupportedAPI)
	mux.HandleFunc("/api/network/", unsupportedAPI)
	mux.HandleFunc("/api/user/messages", func(w http.ResponseWriter, r *http.Request) {
		okResp(w, map[string]interface{}{"total": 0, "messages": []interface{}{}})
	})
	mux.HandleFunc("/api/index", handleIndex)
	mux.HandleFunc("/api/recent", handleList("最近添加", store.Books))
	mux.HandleFunc("/api/hot", handleList("热门书籍", store.Books))
	mux.HandleFunc("/api/library", handleLibraryCompat)
	mux.HandleFunc("/api/reading", handleReading)
	mux.HandleFunc("/api/shelf", handleShelfList)
	mux.HandleFunc("/api/search", handleSearch)
	mux.HandleFunc("/api/book/txt/init", handleTxtInit)
	mux.HandleFunc("/api/read/txt", handleTxtRead)
	mux.HandleFunc("GET /api/book/{id}/reader-bootstrap", handleBootstrap)
	mux.HandleFunc("GET /api/book/{id}", handleBookFallback)
	mux.HandleFunc("/api/book/", handleBookFallback)
	mux.HandleFunc("/read/resource/", handleResource)
	mux.HandleFunc("/read/", handleRead)
	mux.HandleFunc("/get/cover/", handleCover)
	mux.HandleFunc("/get/thumb_60x80/", handleThumb)

	v1 := func(h http.HandlerFunc) http.HandlerFunc { return authCfg.cors(h) }
	mux.HandleFunc("/v1/books", v1(handleV1Books))
	// 书库管理（集合级操作，必须注册在 "/v1/books/" 子树之前）
	mux.HandleFunc("/v1/books/import", v1(authCfg.requireUser(handleV1Import)))
	mux.HandleFunc("/v1/books/rescan", v1(authCfg.requireUser(handleV1Rescan)))
	mux.HandleFunc("/v1/books/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/cover"):
			v1(handleV1Cover)(w, r)
		case strings.HasSuffix(path, "/chapters"):
			v1(handleV1Chapters)(w, r)
		case strings.HasSuffix(path, "/content"):
			v1(handleV1Content)(w, r)
		case strings.HasSuffix(path, "/asset"):
			v1(handleV1Asset)(w, r)
		case strings.HasSuffix(path, "/delete"):
			v1(authCfg.requireUser(handleV1Delete))(w, r)

		case strings.HasSuffix(path, "/progress"):
			v1(authCfg.requireUser(handleV1Progress))(w, r)
		case strings.HasSuffix(path, "/raw"):
			v1(handleV1Raw)(w, r)
		default:
			v1(handleV1Book)(w, r)
		}
	})
	mux.HandleFunc("/v1/me", authCfg.cors(authCfg.requireUser(handleV1Me)))
	mux.HandleFunc("/v1/me/shelf/", authCfg.cors(authCfg.requireUser(handleV1Shelf)))
	mux.HandleFunc("/v1/leaderboard", v1(handleV1Leaderboard))
	mux.HandleFunc("/v1/hooks", func(w http.ResponseWriter, r *http.Request) {
		authCfg.cors(authCfg.requireService(handleV1Hooks))(w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			okResp(w, map[string]interface{}{})
			return
		}
		http.NotFound(w, r)
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           authCfg.cors(mux.ServeHTTP),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("Listening on %s", *addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
