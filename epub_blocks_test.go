package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// buildTestEPUB 造一个最小 EPUB：1 章正文，包含两段文字和两张图（一张 png、一张缺失的）。
func buildTestEPUB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "t.epub")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	write := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write("META-INF/container.xml", `<?xml version="1.0"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
 <rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>`)
	write("OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf">
 <manifest>
  <item id="c1" href="Text/ch1.xhtml" media-type="application/xhtml+xml"/>
  <item id="i1" href="Images/a.png" media-type="image/png"/>
 </manifest>
 <spine><itemref idref="c1"/></spine></package>`)
	write("OEBPS/Text/ch1.xhtml", `<html><head><title>第一章 测试</title></head><body>
<h1>第一章 测试</h1>
<p>第一段文字。</p>
<p><img src="../Images/a.png" alt="图一"/></p>
<p>第二段文字。</p>
<p><img src="../Images/missing.png"/></p>
</body></html>`)
	write("OEBPS/Images/a.png", "\x89PNG\r\n\x1a\nfakedata")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEPUBChapterBlocks(t *testing.T) {
	p := buildTestEPUB(t)
	chapters, err := buildEPUBChapters(p)
	if err != nil || len(chapters) != 1 {
		t.Fatalf("chapters=%d err=%v", len(chapters), err)
	}
	c := chapters[0]
	if c.Title != "第一章 测试" {
		t.Fatalf("title=%q", c.Title)
	}
	var types []string
	var imgs []string
	var texts []string
	for _, b := range c.Blocks {
		types = append(types, b.Type)
		if b.Type == "image" {
			imgs = append(imgs, b.Src)
		} else {
			texts = append(texts, b.Text)
		}
	}
	want := []string{"text", "image", "text"} // 缺失的图被丢掉
	if len(types) != len(want) {
		t.Fatalf("blocks=%v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("blocks=%v want %v", types, want)
		}
	}
	if imgs[0] != "OEBPS/Images/a.png" {
		t.Fatalf("img src=%q", imgs[0])
	}
	if texts[0] != "第一段文字。" || texts[1] != "第二段文字。" {
		t.Fatalf("texts=%q", texts)
	}
	// 纯文本版本不能带上内部占位符
	if c.Text != "第一段文字。\n第二段文字。" {
		t.Fatalf("text=%q", c.Text)
	}
	// 章节开头重复的标题已被去掉
	for _, tx := range texts {
		if tx == "第一章 测试" {
			t.Fatalf("标题没有被去掉: %q", texts)
		}
	}
}

func TestResolveImgSrc(t *testing.T) {
	if got := resolveImgSrc("OEBPS/Text/ch1.xhtml", "../Images/a.png"); got != "OEBPS/Images/a.png" {
		t.Fatalf("got %q", got)
	}
	if got := resolveImgSrc("OEBPS/Text/ch1.xhtml", "Images/a%20b.jpg"); got != "OEBPS/Text/Images/a b.jpg" {
		t.Fatalf("got %q", got)
	}
	if got := resolveImgSrc("OEBPS/Text/ch1.xhtml", "/OEBPS/Images/a.png"); got != "OEBPS/Images/a.png" {
		t.Fatalf("got %q", got)
	}
	if got := resolveImgSrc("OEBPS/Text/ch1.xhtml", "a.png#frag"); got != "OEBPS/Text/a.png" {
		t.Fatalf("got %q", got)
	}
	if got := resolveImgSrc("OEBPS/Text/ch1.xhtml", "../../etc/passwd"); got != "" {
		t.Fatalf("should reject, got %q", got)
	}
}

func TestValidAssetPath(t *testing.T) {
	ok := []string{"OEBPS/Images/a.png", "OEBPS/Images/图 1.jpg"}
	bad := []string{"", "../a.png", "/OEBPS/a.png", "OEBPS/../../etc/a.png",
		"OEBPS/a.txt", "OEBPS/a.html", `OEBPS\a.png`, ".hidden.png"}
	for _, p := range ok {
		if !validAssetPath(p) {
			t.Fatalf("validAssetPath(%q)=false", p)
		}
	}
	for _, p := range bad {
		if validAssetPath(p) {
			t.Fatalf("validAssetPath(%q)=true", p)
		}
	}
}
