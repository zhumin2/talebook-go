package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const sessionCookie = "talebook_session"

func makeSession(userID string) string {
	exp := time.Now().Add(30 * 24 * time.Hour).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(userID)) + "." + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, authCfg.JWTSecret)
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:22]
	return payload + "." + sig
}

func sessionUser(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "guest"
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return "guest"
	}
	payload := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, authCfg.JWTSecret)
	_, _ = mac.Write([]byte(payload))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:22]
	if !hmac.Equal([]byte(parts[2]), []byte(want)) {
		return "guest"
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "guest"
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || string(raw) == "" {
		return "guest"
	}
	return string(raw)
}

// wantsNDJSON reports whether the caller explicitly asks for the streaming
// NDJSON format used by the official Nuxt frontend. Moke, the Android client
// and community clients all expect a single JSON object, so plain JSON is the
// default; the Nuxt stream client opts in with format=ndjson or Accept.
func wantsNDJSON(r *http.Request) bool {
	// The official Nuxt frontend calls /api/library?stream=1 and its streaming
	// helper now sends Accept: application/x-ndjson. Plain JSON is the default
	// for Moke, Android and community clients.
	return r.URL.Query().Get("format") == "ndjson" ||
		r.URL.Query().Get("stream") == "1" ||
		strings.Contains(r.Header.Get("Accept"), "application/x-ndjson")
}

func handleLibraryCompat(w http.ResponseWriter, r *http.Request) {
	if wantsNDJSON(r) {
		handleLibrary(w, r)
		return
	}
	start := intArg(r, "start", 0)
	size := intArg(r, "size", 60)
	q := strings.ToLower(r.URL.Query().Get("name"))
	tag := strings.ToLower(r.URL.Query().Get("tag"))
	format := strings.ToLower(r.URL.Query().Get("format"))
	matched := make([]*Book, 0, len(store.Books))
	for _, b := range store.Books {
		if q != "" && !strings.Contains(strings.ToLower(b.Title+b.Author), q) {
			continue
		}
		if tag != "" {
			found := strings.Contains(strings.ToLower(b.Tag), tag)
			for _, t := range b.Tags {
				if strings.Contains(strings.ToLower(t), tag) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if format != "" && format != strings.ToLower(b.Format) {
			found := false
			for _, f := range b.AvailableFormats {
				if strings.ToLower(f) == format {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		matched = append(matched, b)
	}
	okResp(w, map[string]interface{}{
		"title": "本地书库", "total": len(matched),
		"books": bookList(matched, start, size),
	})
}

func androidUser(w http.ResponseWriter, nickname, username string) {
	if username == "" {
		username = "guest"
	}
	if nickname == "" {
		nickname = username
	}
	okResp(w, map[string]interface{}{
		"user": map[string]interface{}{
			"is_login": true, "is_admin": false,
			"nickname": nickname, "username": username, "avatar": "",
		},
	})
}

func handleSignIn(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	username := strings.ToLower(strings.TrimSpace(r.PostFormValue("username")))
	password := r.PostFormValue("password")
	if want := os.Getenv("TALEBOOK_ACCESS_PASSWORD"); want != "" && password != want {
		okResp(w, map[string]interface{}{"err": "user.password_error", "msg": "密码错误"})
		return
	}
	userID := "guest"
	if username != "" {
		userID = "u_" + username
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: makeSession(userID),
		Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	androidUser(w, username, username)
}

func handleSignOut(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
	})
	okResp(w, map[string]interface{}{})
}

func handleWelcome(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	okResp(w, map[string]interface{}{"err": "free"})
}

func handleCaptchaConfig(w http.ResponseWriter, r *http.Request) {
	okResp(w, map[string]interface{}{
		"config": map[string]interface{}{
			"provider": "", "captcha_id": "", "sdk_url": "", "enabled": false,
			"scenes": map[string]bool{
				"login": false, "welcome": false, "register": false, "reset": false,
			},
		},
	})
}

func handleCaptchaImage(w http.ResponseWriter, r *http.Request) {
	okResp(w, map[string]interface{}{"err": "captcha.disabled", "msg": "验证码未启用"})
}

func booksByIDs(ids []string) []*Book {
	out := make([]*Book, 0, len(ids))
	for _, id := range ids {
		for _, b := range store.Books {
			if stableID(b) == id {
				out = append(out, b)
				break
			}
		}
	}
	return out
}

func handleReading(w http.ResponseWriter, r *http.Request) {
	userID := sessionUser(r)
	ids := make([]string, 0)
	for _, p := range stateStore.AllProgress(userID) {
		ids = append(ids, p.BookID)
	}
	books := booksByIDs(ids)
	okResp(w, map[string]interface{}{"total": len(books), "books": books})
}

func handleShelfList(w http.ResponseWriter, r *http.Request) {
	books := booksByIDs(stateStore.Shelf(sessionUser(r)))
	okResp(w, map[string]interface{}{"total": len(books), "books": books})
}

func numericID(r *http.Request, suffix string) (*Book, bool) {
	raw := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/book/"), suffix)
	raw = strings.Trim(raw, "/")
	if n, err := strconv.Atoi(raw); err == nil {
		if b := store.Get(n); b != nil {
			return b, true
		}
	}
	return nil, false
}

func handleReadState(w http.ResponseWriter, r *http.Request) {
	b, ok := numericID(r, "/readstate")
	state := map[string]interface{}{
		"page": 0, "percentage": 0.0, "updated": "",
		"favorite": 0, "wants": 0, "read_state": 0,
	}
	if ok {
		if p, found := stateStore.GetProgress(sessionUser(r), stableID(b)); found {
			state["page"] = p.Chapter
			state["percentage"] = p.Percent
			state["updated"] = p.UpdatedAt.Format(time.RFC3339)
			state["read_state"] = 1
		}
	}
	okResp(w, map[string]interface{}{"book": map[string]interface{}{"state": state}})
}

func handleSetShelf(w http.ResponseWriter, r *http.Request) {
	b, ok := numericID(r, "/shelf")
	if !ok {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	var body struct {
		Shelf bool `json:"shelf"`
	}
	if err := decodeJSON(r.Body, &body); err != nil {
		okResp(w, map[string]interface{}{"err": "params.invalid"})
		return
	}
	userID := sessionUser(r)
	_, _ = stateStore.ToggleShelf(userID, stableID(b), body.Shelf)
	stateStore.emit("shelf", userID, stableID(b), map[string]interface{}{
		"title": b.Title, "in_shelf": body.Shelf,
	})
	okResp(w, map[string]interface{}{"shelf": body.Shelf})
}

func bookFileContentType(ext string) string {
	switch strings.ToLower(ext) {
	case "epub":
		return "application/epub+zip"
	case "pdf":
		return "application/pdf"
	default:
		return "application/octet-stream"
	}
}

func handleBookFile(w http.ResponseWriter, r *http.Request, idStr string) {
	dot := strings.LastIndex(idStr, ".")
	if dot < 0 {
		okResp(w, map[string]interface{}{"err": "params.book.invalid"})
		return
	}
	idPart, ext := idStr[:dot], idStr[dot+1:]
	id, err := strconv.Atoi(idPart)
	if err != nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	b := store.Get(id)
	if b == nil {
		apiErr(w, http.StatusNotFound, "book.not_found", "书籍不存在")
		return
	}
	if !strings.EqualFold(ext, b.Format) && !strings.EqualFold(ext, filepath.Ext(b.Path)[1:]) {
		apiErr(w, http.StatusNotFound, "format.not_found", "格式不存在")
		return
	}
	f, err := os.Open(b.Path)
	if err != nil {
		apiErr(w, 500, "file.open_failed", err.Error())
		return
	}
	defer f.Close()
	ct := bookFileContentType(ext)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%d.%s\"", id, ext))
	w.Header().Set("ETag", `"`+b.Revision+`"`)
	http.ServeContent(w, r, fmt.Sprintf("%d.%s", id, ext), time.Time{}, f)
}

func handleBookFallback(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	rest := strings.TrimPrefix(path, "/api/book/")
	switch {
	case strings.HasSuffix(path, "/readstate"):
		handleReadState(w, r)
	case strings.HasSuffix(path, "/progress"):
		handleMokeProgress(w, r)
	case strings.HasSuffix(path, "/shelf") && r.Method == http.MethodPost:
		handleSetShelf(w, r)
	case path == "/api/book/nav":
		okResp(w, map[string]interface{}{"navs": []interface{}{}})
	case strings.HasSuffix(path, "/reader-bootstrap"):
		handleBootstrap(w, r)
	case strings.HasSuffix(path, "/txt/chapters"):
		handleMokeTxtChapters(w, r)
	case strings.HasSuffix(path, "/txt/content"):
		handleMokeTxtContent(w, r)
	case strings.HasSuffix(path, "/annotations"), strings.Contains(rest, "/comic/"):
		unsupportedAPI(w, r)
	case strings.Contains(rest, ".") && !strings.HasSuffix(rest, ".json"):
		handleBookFile(w, r, rest)
	default:
		handleBook(w, r)
	}
}

// unsupportedAPI answers endpoints that are intentionally out of scope for
// the EPUB/TXT-only Go prototype. A structured 404 makes Moke's capability
// discovery mark them unsupported instead of trusting an empty 200 response.
func unsupportedAPI(w http.ResponseWriter, r *http.Request) {
	apiErr(w, http.StatusNotFound, "api.not_found", "该接口在 Go 原型中未实现")
}
