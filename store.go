package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type BookFile struct {
	Format         string `json:"format"`
	Size           int64  `json:"size"`
	Href           string `json:"href"`
	OnlineReadable bool   `json:"online_readable"`
}

type Book struct {
	ID               int                    `json:"id"`
	Title            string                 `json:"title"`
	Author           string                 `json:"author"`
	Authors          []string               `json:"authors"`
	AuthorSort       string                 `json:"author_sort"`
	Tag              string                 `json:"tag"`
	Tags             []string               `json:"tags"`
	Publisher        string                 `json:"publisher"`
	Comments         string                 `json:"comments"`
	Series           string                 `json:"series"`
	Language         string                 `json:"language"`
	Rating           int                    `json:"rating"`
	Timestamp        string                 `json:"timestamp"`
	Pubdate          string                 `json:"pubdate"`
	Img              string                 `json:"img"`
	Thumb            string                 `json:"thumb"`
	AvailableFormats []string               `json:"available_formats"`
	Files            []BookFile             `json:"files"`
	State            map[string]interface{} `json:"state"`
	MediaType        string                 `json:"media_type"`
	OnlineReadable   bool                   `json:"online_readable"`
	Scope            string                 `json:"scope"`
	IsPublic         bool                   `json:"is_public"`
	IsOwner          bool                   `json:"is_owner"`

	Path      string   `json:"-"`
	Format    string   `json:"-"`
	Revision  string   `json:"-"`
	CoverPath string   `json:"-"`
	StableID  string   `json:"-"`
	Txt       *TxtInfo `json:"-"`
}

type Store struct {
	Books []*Book
	byID  map[int]*Book
	Root  string
}

func NewStore(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	s := &Store{Root: abs, byID: map[int]*Book{}}
	if err := s.Scan(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Scan() error {
	var paths []string
	err := filepath.WalkDir(s.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".epub" || ext == ".txt" {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(paths)

	// 先构建新表，扫完再整体替换：中途有请求读到的是旧表，不会看到半截数据
	books := make([]*Book, 0, len(paths))
	byID := make(map[int]*Book, len(paths))
	for i, p := range paths {
		id := i + 1
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(p))
		format := strings.TrimPrefix(ext, ".")
		b := &Book{
			ID:               id,
			Title:            strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)),
			Author:           "未知作者",
			Authors:          []string{"未知作者"},
			AuthorSort:       "未知作者",
			Tags:             []string{},
			Comments:         "",
			Series:           "",
			Language:         "zh-CN",
			Rating:           0,
			Timestamp:        st.ModTime().UTC().Format("2006-01-02 15:04:05.000000+00:00"),
			Pubdate:          st.ModTime().UTC().Format("2006-01-02 15:04:05+00:00"),
			Img:              fmt.Sprintf("/get/cover/%d.jpg?t=%d", id, st.ModTime().Unix()),
			Thumb:            fmt.Sprintf("/get/thumb_60x80/%d.jpg?t=%d", id, st.ModTime().Unix()),
			AvailableFormats: []string{format},
			Files: []BookFile{{
				Format:         format,
				Size:           st.Size(),
				Href:           fmt.Sprintf("/api/book/%d.%s", id, format),
				OnlineReadable: true,
			}},
			State: map[string]interface{}{
				"favorite": false, "favorite_date": "", "wants": false, "wants_date": "",
				"read_state": 0, "read_date": "", "online_read": false, "download": false,
			},
			MediaType:      "application/" + format,
			OnlineReadable: true,
			Scope:          "public",
			IsPublic:       true,
			IsOwner:        true,
			Path:           p,
			Format:         format,
			Revision:       fmt.Sprintf("%d", st.ModTime().UnixNano()),
		}
		b.Tag = strings.Join(b.Tags, " / ")

		if format == "epub" {
			mi, err := parseEPUB(p)
			if err == nil {
				if mi.Title != "" {
					b.Title = mi.Title
				}
				if len(mi.Authors) > 0 {
					b.Author = strings.Join(mi.Authors, ", ")
					b.Authors = mi.Authors
					b.AuthorSort = mi.Authors[0]
				}
				b.Comments = mi.Description
				b.Language = mi.Language
				b.CoverPath = mi.CoverPath
			}
		} else if format == "txt" {
			info, err := parseTXT(p)
			if err == nil {
				b.Txt = info
				b.Comments = fmt.Sprintf("TXT 文本，%d 章节，编码 %s", len(info.Content), info.Encoding)
				if info.Title != "" {
					b.Title = info.Title
				}
			}
		}
		books = append(books, b)
		byID[id] = b
	}
	s.Books = books
	s.byID = byID
	return nil
}

func (s *Store) Get(id int) *Book { return s.byID[id] }

func (s *Store) Stats() (books, authors, publishers, tags, formats int) {
	books = len(s.Books)
	as := map[string]bool{}
	ps := map[string]bool{}
	ts := map[string]bool{}
	fs := map[string]bool{}
	for _, b := range s.Books {
		for _, a := range b.Authors {
			as[a] = true
		}
		if b.Publisher != "" {
			ps[b.Publisher] = true
		}
		for _, t := range b.Tags {
			ts[t] = true
		}
		for _, f := range b.AvailableFormats {
			fs[f] = true
		}
	}
	return books, len(as), len(ps), len(ts), len(fs)
}

func writeJSON(w interface{ Write([]byte) (int, error) }, v interface{}) {
	b, _ := json.Marshal(v)
	_, _ = w.Write(b)
}
