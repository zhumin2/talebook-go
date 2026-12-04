package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

type Chapter struct {
	Title string `json:"title"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

type TxtInfo struct {
	Encoding string    `json:"encoding"`
	Name     string    `json:"name"`
	Title    string    `json:"title"`
	Content  []Chapter `json:"content"`
	Text     string    `json:"-"`
}

var chapterRE = regexp.MustCompile(`^\s*(第[零一二三四五六七八九十百千万0-9０-９]+[章节回卷部篇集].*|Chapter\s+\d+.*|CHAPTER\s+\d+.*)$`)

func decodeTXT(raw []byte) (string, string) {
	if utf8.Valid(raw) {
		s := string(raw)
		s = strings.TrimPrefix(s, "\xef\xbb\xbf")
		return s, "utf-8"
	}
	dec := simplifiedchinese.GB18030.NewDecoder()
	out, _, err := transform.Bytes(dec, raw)
	if err == nil && utf8.Valid(out) {
		return string(out), "gb18030"
	}
	dec = simplifiedchinese.GBK.NewDecoder()
	out, _, err = transform.Bytes(dec, raw)
	if err == nil && utf8.Valid(out) {
		return string(out), "gbk"
	}
	return string(raw), "unknown"
}

func parseTXT(filePath string) (*TxtInfo, error) {
	// 必须显式关闭：Windows 上没关的句柄会让文件删不掉（书库删除会报「另一个进程占用」），
	// 每次扫描还会再泄漏一个。
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(f)
	closeErr := f.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	text, enc := decodeTXT(data)
	info := &TxtInfo{Encoding: enc, Name: "正文", Text: text}

	lines := strings.Split(text, "\n")
	offset := 0
	var marks []Chapter
	for _, line := range lines {
		lineBytes := len([]byte(line)) + 1
		title := strings.TrimSpace(line)
		if chapterRE.MatchString(title) && len(title) < 120 {
			marks = append(marks, Chapter{Title: title, Start: offset})
		}
		offset += lineBytes
	}
	total := len([]byte(text))
	if len(marks) == 0 {
		info.Content = []Chapter{{Title: "正文", Start: 0, End: total}}
	} else {
		if marks[0].Start > 0 {
			marks = append([]Chapter{{Title: "前言", Start: 0}}, marks...)
		}
		for i := range marks {
			if i+1 < len(marks) {
				marks[i].End = marks[i+1].Start
			} else {
				marks[i].End = total
			}
		}
		info.Content = marks
	}
	if len(marks) > 0 {
		info.Title = strings.TrimSpace(marks[0].Title)
	}
	return info, nil
}

func txtContent(info *TxtInfo, start, end int) string {
	if start < 0 {
		start = 0
	}
	raw := []byte(info.Text)
	if start > len(raw) {
		start = len(raw)
	}
	if end < 0 || end > len(raw) {
		end = len(raw)
	}
	if end < start {
		end = start
	}
	content := string(raw[start:end])
	content = strings.ReplaceAll(content, "\r", "")
	content = strings.ReplaceAll(content, "\n", "<br>")
	content = strings.ReplaceAll(content, "\t", "&nbsp;&nbsp;&nbsp;&nbsp;")
	if !utf8.ValidString(content) {
		content = strings.ToValidUTF8(content, "")
	}
	return fmt.Sprintf("%s", content)
}

func bytesRange(data []byte, start, end int) []byte {
	if start < 0 {
		start = 0
	}
	if start > len(data) {
		start = len(data)
	}
	if end < 0 || end > len(data) {
		end = len(data)
	}
	if end < start {
		end = start
	}
	return data[start:end]
}

var _ = bytes.MinRead
