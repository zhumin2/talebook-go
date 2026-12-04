package main

import (
	"archive/zip"
	"encoding/xml"
	"html"
	"io"
	"net/url"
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

// EpubBlock 是章节里的一小块内容：一段文字，或者一张插图。
// 客户端按 blocks 顺序渲染；Text 仍保留纯文字版本，兼容只认 text 的老客户端。
type EpubBlock struct {
	Type string `json:"type"`           // "text" | "image"
	Text string `json:"text,omitempty"` // type=text 时的段落文字
	Src  string `json:"src,omitempty"`  // type=image 时图片在 EPUB 内的路径
	Alt  string `json:"alt,omitempty"`
}

type EpubChapter struct {
	Index  int         `json:"index"`
	Title  string      `json:"title"`
	Text   string      `json:"text"`
	Href   string      `json:"href"`
	Blocks []EpubBlock `json:"blocks,omitempty"`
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
	imgTagRE = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	imgSrcRE = regexp.MustCompile(`(?is)\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	imgAltRE = regexp.MustCompile(`(?is)\balt\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	// imgMark 是图片占位行前缀（\x00 在正常正文里不会出现，不会与书籍内容冲突）
	imgMark    = "\x00IMG:"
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

// 只有这些扩展名才当插图，避免把装饰性的 svg/字体也塞进正文。
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true,
}

func attrOf(re *regexp.Regexp, tag string) string {
	m := re.FindStringSubmatch(tag)
	if len(m) == 0 {
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// resolveImgSrc 把章节里的相对 src 解析成 EPUB 内的绝对路径（path.Clean 之后的形式），
// 处理 %20 之类的转义、#fragment / ?query，以及以 / 开头的写法。
func resolveImgSrc(chapterPath, src string) string {
	s := strings.TrimSpace(src)
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	// 以 / 开头的是相对 EPUB 根目录的写法，不能再拼章节目录
	fromRoot := strings.HasPrefix(s, "/")
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return ""
	}
	// 图片引用本来就常写成 ../Images/x.png，所以先按章节所在目录解析，
	// 再检查解析结果没有跳出 ZIP 根目录（path.Clean 会把越界的前缀吃掉，
	// 所以要先用相对路径里的 ".." 层数判断）。
	dirSegs := len(strings.Split(path.Dir(chapterPath), "/"))
	ups := 0
	for _, seg := range strings.Split(path.Clean(s), "/") {
		if seg != ".." {
			break
		}
		ups++
	}
	if ups >= dirSegs {
		return ""
	}
	clean := path.Clean(s)
	if !fromRoot {
		clean = path.Clean(path.Join(path.Dir(chapterPath), s))
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return ""
	}
	return clean
}

// htmlToBlocks 把一章的 XHTML 拆成「文字段 / 插图」块序列。
// 做法：先把 <img> 换成独占一行的哨兵标记，再走原来的 htmlToText 清洗流程，
// 最后按行把哨兵还原成 image 块——图片在正文里的相对位置不会丢。
func htmlToBlocks(src, chapterPath string, files map[string]*zip.File) []EpubBlock {
	src = scriptRE.ReplaceAllString(src, "")
	var pending []EpubBlock
	src = imgTagRE.ReplaceAllStringFunc(src, func(tag string) string {
		inner := resolveImgSrc(chapterPath, attrOf(imgSrcRE, tag))
		if inner == "" || files[inner] == nil || !imageExts[strings.ToLower(path.Ext(inner))] {
			return "\n"
		}
		pending = append(pending, EpubBlock{
			Type: "image", Src: inner, Alt: html.UnescapeString(attrOf(imgAltRE, tag)),
		})
		return "\n" + imgMark + itoa(len(pending)-1) + "\n"
	})
	text := htmlToText(src)

	blocks := make([]EpubBlock, 0, len(pending)+8)
	var buf []string
	flush := func() {
		if len(buf) == 0 {
			return
		}
		blocks = append(blocks, EpubBlock{Type: "text", Text: strings.Join(buf, "\n")})
		buf = buf[:0]
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, imgMark) {
			idx, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, imgMark)))
			if err == nil && idx >= 0 && idx < len(pending) {
				flush()
				blocks = append(blocks, pending[idx])
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			buf = append(buf, line)
		}
	}
	flush()
	return blocks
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
		blocks := htmlToBlocks(string(raw), name, files)
		// 开头重复的章节标题只可能出现在第一个文字块里
		for bi := range blocks {
			if blocks[bi].Type != "text" {
				continue
			}
			blocks[bi].Text = stripLeadingHeading(blocks[bi].Text, title)
			if strings.TrimSpace(blocks[bi].Text) == "" {
				blocks = append(blocks[:bi], blocks[bi+1:]...)
			}
			break
		}
		var sb strings.Builder
		for _, b := range blocks {
			if b.Type != "text" {
				continue
			}
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(b.Text)
		}
		text := sb.String()
		if text == "" && len(blocks) == 0 {
			continue
		}
		out = append(out, EpubChapter{
			Index: len(out), Title: title, Text: text, Href: name, Blocks: blocks,
		})
	}
	return out, nil
}
