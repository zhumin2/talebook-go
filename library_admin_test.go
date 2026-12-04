package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) {
	t.Helper()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store = st
}

func uploadEPUB(t *testing.T, name string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(importField, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(body); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/books/import", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	handleV1Import(rec, req)
	return rec
}

func TestImportRejectsBadFiles(t *testing.T) {
	newTestStore(t)
	if rec := uploadEPUB(t, "a.exe", []byte("MZ")); rec.Code != http.StatusBadRequest {
		t.Fatalf("exe 应被拒: %d %s", rec.Code, rec.Body.String())
	}
	if rec := uploadEPUB(t, "a.epub", []byte("not a zip")); rec.Code != http.StatusBadRequest {
		t.Fatalf("假 epub 应被拒: %d %s", rec.Code, rec.Body.String())
	}
	if len(store.Books) != 0 {
		t.Fatalf("被拒的文件不应留在书库: %d", len(store.Books))
	}
}

func TestImportSaveAndDelete(t *testing.T) {
	newTestStore(t)
	// 一个最小的合法 EPUB（只要 zip 头就够导入校验；解析失败会退回文件名当书名）
	src := buildTestEPUB(t)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	rec := uploadEPUB(t, "新书.epub", data)
	if rec.Code != http.StatusOK {
		t.Fatalf("导入失败: %d %s", rec.Code, rec.Body.String())
	}
	if len(store.Books) != 1 {
		t.Fatalf("导入后书数 = %d", len(store.Books))
	}
	b := store.Books[0]
	if filepath.Dir(b.Path) != store.Root {
		t.Fatalf("书应存在书库目录: %s", b.Path)
	}
	// 同名再传一次不能覆盖
	rec = uploadEPUB(t, "新书.epub", data)
	if rec.Code != http.StatusOK || len(store.Books) != 2 {
		t.Fatalf("同名文件应另存: %d %d", rec.Code, len(store.Books))
	}
	// 删除
	req := httptest.NewRequest(http.MethodDelete, "/v1/books/"+stableID(b)+"/delete", nil)
	drec := httptest.NewRecorder()
	handleV1Delete(drec, req)
	if drec.Code != http.StatusOK {
		t.Fatalf("删除失败: %d %s", drec.Code, drec.Body.String())
	}
	if _, err := os.Stat(b.Path); !os.IsNotExist(err) {
		t.Fatalf("文件应被删除: %v", err)
	}
	if len(store.Books) != 1 {
		t.Fatalf("删除后书数 = %d", len(store.Books))
	}
}

func TestSafeBookFilename(t *testing.T) {
	ok := map[string]string{
		"书.epub":                "书.epub",
		"../../etc/passwd.epub": "passwd.epub",
		"a/b/c.TXT":             "c.TXT",
		"tab\tname.epub":        "tabname.epub",
	}
	for in, want := range ok {
		got, valid := safeBookFilename(in)
		if !valid || got != want {
			t.Fatalf("safeBookFilename(%q) = %q,%v want %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{"", "..", "a.exe", "a.pdf", "a", ".epub"} {
		if _, valid := safeBookFilename(bad); valid {
			t.Fatalf("safeBookFilename(%q) 应无效", bad)
		}
	}
}
