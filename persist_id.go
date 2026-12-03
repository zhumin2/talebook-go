package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

func contentFingerprint(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func legacyStableID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])[:16]
}

type idCandidate struct {
	book        *Book
	fingerprint string
	legacy      string
}

func assignPersistentIDs(s *Store, st *StateStore) error {
	cands := make([]idCandidate, 0, len(s.Books))
	for _, b := range s.Books {
		fp, err := contentFingerprint(b.Path)
		if err != nil {
			return fmt.Errorf("fingerprint %s: %w", b.Path, err)
		}
		cands = append(cands, idCandidate{
			book: b, fingerprint: fp, legacy: legacyStableID(b.Path),
		})
	}

	st.mu.Lock()
	if st.data.Books == nil {
		st.data.Books = map[string]*BookIDRecord{}
	}
	maxID := 0
	for _, rec := range st.data.Books {
		if rec.ID > maxID {
			maxID = rec.ID
		}
	}

	byFingerprint := map[string]*BookIDRecord{}
	for _, rec := range st.data.Books {
		byFingerprint[rec.Fingerprint] = rec
	}
	byLegacy := map[string]*BookIDRecord{}
	for _, rec := range st.data.Books {
		if rec.Path != "" {
			byLegacy[legacyStableID(rec.Path)] = rec
		}
	}

	aliasMap := map[string]string{}
	for _, c := range cands {
		rec := byFingerprint[c.fingerprint]
		if rec == nil {
			rec = byLegacy[c.legacy]
		}
		if rec == nil {
			maxID++
			rec = &BookIDRecord{
				ID: maxID, StableID: c.fingerprint,
			}
		}
		if rec.StableID == "" {
			rec.StableID = c.fingerprint
		}
		rec.Fingerprint = c.fingerprint
		rec.Path = c.book.Path
		rec.Title = c.book.Title
		st.data.Books[rec.StableID] = rec
		byFingerprint[c.fingerprint] = rec

		rec.Aliases = appendAlias(rec.Aliases, c.legacy)
		rec.Aliases = appendAlias(rec.Aliases, rec.StableID)

		c.book.ID = rec.ID
		c.book.StableID = rec.StableID
		aliasMap[c.legacy] = rec.StableID

		refreshBookURLs(c.book)
	}

	s.byID = map[int]*Book{}
	for _, b := range s.Books {
		s.byID[b.ID] = b
	}

	for _, u := range st.data.Users {
		if u == nil {
			continue
		}
		for old, p := range u.Progress {
			if fresh, ok := aliasMap[old]; ok && fresh != old {
				delete(u.Progress, old)
				p.BookID = fresh
				u.Progress[fresh] = p
			}
		}
		freshShelf := map[string]bool{}
		for old, on := range u.Shelf {
			if fresh, ok := aliasMap[old]; ok {
				freshShelf[fresh] = on
			} else {
				freshShelf[old] = on
			}
		}
		u.Shelf = freshShelf
	}
	st.mu.Unlock()

	if err := st.save(); err != nil {
		return err
	}
	sort.Slice(s.Books, func(i, j int) bool { return s.Books[i].ID < s.Books[j].ID })
	return nil
}

func appendAlias(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

var legacySeedAliases = map[string]string{
	"252facbff584c30f": "id:1",
	"9e76f76fb534347e": "id:2",
	"7857629d93ddb2f8": "id:3",
}

func resolveAlias(sid string) string {
	stateStore.mu.RLock()
	defer stateStore.mu.RUnlock()
	for stable, rec := range stateStore.data.Books {
		for _, a := range rec.Aliases {
			if a == sid {
				return stable
			}
		}
	}
	if hint, ok := legacySeedAliases[sid]; ok && strings.HasPrefix(hint, "id:") {
		n, err := strconv.Atoi(strings.TrimPrefix(hint, "id:"))
		if err == nil {
			for stable, rec := range stateStore.data.Books {
				if rec.ID == n {
					return stable
				}
			}
		}
	}
	return ""
}

func refreshBookURLs(b *Book) {
	stamp := b.Revision
	if len(stamp) > 12 {
		stamp = stamp[:12]
	}
	b.Img = fmt.Sprintf("/get/cover/%d.jpg?t=%s", b.ID, stamp)
	b.Thumb = fmt.Sprintf("/get/thumb_60x80/%d.jpg?t=%s", b.ID, stamp)
	for i := range b.Files {
		b.Files[i].Href = fmt.Sprintf("/api/book/%d.%s", b.ID, b.Files[i].Format)
	}
}
