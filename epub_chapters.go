package main

import (
	"archive/zip"
	"encoding/xml"
	"html"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func xmlDecode(r io.Reader, v interface{}) error {
	return xml.NewDecoder(r).Decode(v)
}

func itoa(n int) string { return strconv.Itoa(n) }

func sortStrings(s []string) { sort.Strings(s) }

type EpubChapter struct {
	Index int    `json:"index"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Href  string `json:"href"`
}

type opfWithSpine struct {
	XMLName  xml.Name `xml:"package"`
	Manifest struct {
		Items []struct {
			ID        string `xml:"id,attr"`
			Href      string `xml:"href,attr"`
			MediaType string `xml:"media-type,attr"`
		} `xml:"item"`
	} `xml:"manifest"`
	Spine struct {
		ItemRefs []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

var (
	tagRE      = regexp.MustCompile(`(?is)<[^>]+>`)
	blockEndRE = regexp.MustCompile(`(?i)</(p|div|h[1-6]|li|br|section|article|blockquote)\s*>`)
	brRE       = regexp.MustCompile(`(?i)<br\s*/?>`)
	scriptRE   = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	spaceRE    = regexp.MustCompile(`[ \t\x{00a0}]+`)
	newlineRE  = regexp.MustCompile(`\n{3,}`)
	headingRE  = regexp.MustCompile(`(?is)<h[1-6][^>]*>(.*?)</h[1-6]>`)
	docTitleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func htmlToText(src string) string {
	s := scriptRE.ReplaceAllString(src, "")
	s = brRE.ReplaceAllString(s, "\n")
	s = blockEndRE.ReplaceAllString(s, "$0\n")
	s = tagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r", "")
	s = spaceRE.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	s = strings.Join(out, "\n")
	s = newlineRE.ReplaceAllString(s, "\n\n")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	return strings.TrimSpace(s)
}

func pickHeading(src string, fallback string) string {
	if m := headingRE.FindStringSubmatch(src); len(m) > 1 {
		t := strings.TrimSpace(htmlToText(m[1]))
		if t != "" {
			return t
		}
	}
	if m := docTitleRE.FindStringSubmatch(src); len(m) > 1 {
		t := strings.TrimSpace(htmlToText(m[1]))
		if t != "" {
			return t
		}
	}
	return fallback
}

// stripLeadingHeading 去掉正文开头重复出现的章节标题。
// 很多 EPUB 把 <h1>标题</h1> 放在 body 里，pickHeading 已把它作为章节标题，
// 阅读页再显示一次就会出现「标题 / 标题 / 标题」三连。只删与标题完全相同的
// 开头行（最多 3 行），不做模糊匹配，避免误删正文。
func stripLeadingHeading(text, title string) string {
	t := strings.TrimSpace(title)
	if t == "" || text == "" {
		return text
	}
	flat := strings.Join(strings.Fields(t), "")
	lines := strings.Split(text, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	removed := 0
	for i < len(lines) && removed < 3 {
		line := strings.TrimSpace(lines[i])
		if line == t || strings.Join(strings.Fields(line), "") == flat {
			i++
			removed++
			continue
		}
		// 标题被拆成两行（如「第一章」+「章节名」）：合并后若与标题一致，一起删掉
		if removed == 0 && i+1 < len(lines) {
			joined := line + strings.TrimSpace(lines[i+1])
			if joined == t || strings.Join(strings.Fields(joined), "") == flat {
				i += 2
				removed++
				continue
			}
		}
		break
	}
	if removed == 0 {
		return text
	}
	return strings.TrimSpace(strings.Join(lines[i:], "\n"))
}

func buildEPUBChapters(filePath string) ([]EpubChapter, error) {
	r, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	files := map[string]*zip.File{}
	for _, f := range r.File {
		files[f.Name] = f
	}

	opfPath := "OEBPS/content.opf"
	if cf, ok := files["META-INF/container.xml"]; ok {
		if rc, err := cf.Open(); err == nil {
			var c epubContainer
			decodeErr := xmlDecode(rc, &c)
			rc.Close()
			if decodeErr == nil && len(c.RootFiles.RootFile) > 0 {
				opfPath = c.RootFiles.RootFile[0].FullPath
			}
		}
	}
	if _, ok := files[opfPath]; !ok {
		for name := range files {
			if strings.HasSuffix(strings.ToLower(name), ".opf") {
				opfPath = name
				break
			}
		}
	}
	of, ok := files[opfPath]
	if !ok {
		return []EpubChapter{}, nil
	}
	rc, err := of.Open()
	if err != nil {
		return nil, err
	}
	var pkg opfWithSpine
	decodeErr := xmlDecode(rc, &pkg)
	rc.Close()
	if decodeErr != nil {
		return nil, decodeErr
	}

	hrefByID := map[string]string{}
	for _, item := range pkg.Manifest.Items {
		hrefByID[item.ID] = item.Href
	}
	base := path.Dir(opfPath)

	order := make([]string, 0, len(pkg.Spine.ItemRefs))
	for _, ref := range pkg.Spine.ItemRefs {
		href, ok := hrefByID[ref.IDRef]
		if !ok || !strings.Contains(strings.ToLower(href), "html") {
			continue
		}
		order = append(order, path.Clean(path.Join(base, href)))
	}
	if len(order) == 0 {
		for name := range files {
			lower := strings.ToLower(name)
			if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".xhtml") {
				order = append(order, name)
			}
		}
		sortStrings(order)
	}

	out := make([]EpubChapter, 0, len(order))
	for i, name := range order {
		f, ok := files[name]
		if !ok {
			continue
		}
		frc, err := f.Open()
		if err != nil {
			continue
		}
		// 必须 io.ReadAll：zip 条目的一次 Read 只返回第一段（约 32KB），
		// 更长的 XHTML 会被截断，正文后半截丢失（与封面读取是同一个坑）。
		raw, err := io.ReadAll(frc)
		frc.Close()
		if err != nil {
			continue
		}
		title := pickHeading(string(raw), "第 "+itoa(i+1)+" 节")
		text := stripLeadingHeading(htmlToText(string(raw)), title)
		if text == "" {
			continue
		}
		out = append(out, EpubChapter{
			Index: len(out), Title: title, Text: text, Href: name,
		})
	}
	return out, nil
}
