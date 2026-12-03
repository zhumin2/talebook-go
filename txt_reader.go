package main

import (
	"net/http"
	"strconv"
	"strings"
)

// handleMokeTxtChapters exposes TXT chapter metadata in a form that the
// native Moke TXT reader can consume without knowing byte offsets.
func handleMokeTxtChapters(w http.ResponseWriter, r *http.Request) {
	b := bookFromReaderPath(r, "/txt/chapters")
	if b == nil || b.Txt == nil {
		apiErr(w, http.StatusBadRequest, "format.error", "非 TXT 书籍或书籍不存在")
		return
	}
	type chapter struct {
		Index int    `json:"index"`
		Title string `json:"title"`
		Chars int    `json:"chars"`
	}
	items := make([]chapter, 0, len(b.Txt.Content))
	for i, c := range b.Txt.Content {
		chars := c.End - c.Start
		if chars < 0 {
			chars = 0
		}
		items = append(items, chapter{Index: i, Title: c.Title, Chars: chars})
	}
	okResp(w, map[string]interface{}{
		"book_id":  b.ID,
		"format":   "txt",
		"encoding": b.Txt.Encoding,
		"chapters": items,
		"total":    len(items),
	})
}

// handleMokeTxtContent returns one chapter as plain text. Keeping the text in
// a JSON string (rather than injecting HTML) avoids XSS from untrusted books.
func handleMokeTxtContent(w http.ResponseWriter, r *http.Request) {
	b := bookFromReaderPath(r, "/txt/content")
	if b == nil || b.Txt == nil {
		apiErr(w, http.StatusBadRequest, "format.error", "非 TXT 书籍或书籍不存在")
		return
	}
	index := intArg(r, "chapter", 0)
	if index < 0 || index >= len(b.Txt.Content) {
		apiErr(w, http.StatusBadRequest, "chapter.invalid", "章节不存在")
		return
	}
	c := b.Txt.Content[index]
	prev, next := -1, -1
	if index > 0 {
		prev = index - 1
	}
	if index+1 < len(b.Txt.Content) {
		next = index + 1
	}
	okResp(w, map[string]interface{}{
		"book_id": b.ID,
		"format":  "txt",
		"chapter": index,
		"title":   c.Title,
		"text":    txtPlain(b.Txt, c.Start, c.End),
		"prev":    prev,
		"next":    next,
		"total":   len(b.Txt.Content),
	})
}

func bookFromReaderPath(r *http.Request, suffix string) *Book {
	idStr := strings.TrimSuffix(r.URL.Path, suffix)
	idStr = strings.TrimPrefix(idStr, "/api/book/")
	idStr = strings.TrimSuffix(idStr, "/")
	if id, err := strconv.Atoi(idStr); err == nil {
		return store.Get(id)
	}
	return nil
}
