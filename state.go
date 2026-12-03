package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Progress struct {
	BookID    string    `json:"book_id"`
	Chapter   int       `json:"chapter"`
	Offset    int       `json:"offset"`
	Percent   float64   `json:"percent"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

type UserState struct {
	Progress       map[string]Progress        `json:"progress"`
	Shelf          map[string]bool            `json:"shelf"`
	ReaderProgress map[string]json.RawMessage `json:"reader_progress,omitempty"`
}

type Hook struct {
	URL    string   `json:"url"`
	Events []string `json:"events"`
	Secret string   `json:"secret"`
}

type BookIDRecord struct {
	ID          int      `json:"id"`
	StableID    string   `json:"stable_id"`
	Path        string   `json:"path"`
	Title       string   `json:"title"`
	Fingerprint string   `json:"fingerprint"`
	Aliases     []string `json:"aliases,omitempty"`
}

type AppState struct {
	Users map[string]*UserState    `json:"users"`
	Hooks []Hook                   `json:"hooks"`
	Books map[string]*BookIDRecord `json:"books"`
}

type StateStore struct {
	mu   sync.RWMutex
	path string
	data AppState
}

func NewStateStore(path string) (*StateStore, error) {
	s := &StateStore{path: path, data: AppState{
		Users: map[string]*UserState{},
		Hooks: []Hook{},
		Books: map[string]*BookIDRecord{},
	}}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return nil, fmt.Errorf("state: corrupt %s: %w", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if s.data.Users == nil {
		s.data.Users = map[string]*UserState{}
	}
	if s.data.Books == nil {
		s.data.Books = map[string]*BookIDRecord{}
	}
	return s, nil
}

func (s *StateStore) save() error {
	s.mu.Lock()
	raw, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *StateStore) userState(userID string) *UserState {
	u := s.data.Users[userID]
	if u == nil {
		u = &UserState{
			Progress:       map[string]Progress{},
			Shelf:          map[string]bool{},
			ReaderProgress: map[string]json.RawMessage{},
		}
		s.data.Users[userID] = u
	}
	if u.Progress == nil {
		u.Progress = map[string]Progress{}
	}
	if u.Shelf == nil {
		u.Shelf = map[string]bool{}
	}
	if u.ReaderProgress == nil {
		u.ReaderProgress = map[string]json.RawMessage{}
	}
	return u
}

// SetReaderProgress stores the full moke.readest.progress.v1 payload so that
// Moke can restore location/section/page information verbatim.
func (s *StateStore) SetReaderProgress(userID, bookID string, raw json.RawMessage) error {
	s.mu.Lock()
	cp := append(json.RawMessage(nil), raw...)
	s.userState(userID).ReaderProgress[bookID] = cp
	s.mu.Unlock()
	return s.save()
}

func (s *StateStore) GetReaderProgress(userID, bookID string) (json.RawMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.data.Users[userID]
	if u == nil {
		return nil, false
	}
	raw, ok := u.ReaderProgress[bookID]
	if !ok || len(raw) == 0 {
		return nil, false
	}
	return append(json.RawMessage(nil), raw...), true
}

func (s *StateStore) SetProgress(userID string, p Progress) error {
	s.mu.Lock()
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	s.userState(userID).Progress[p.BookID] = p
	s.mu.Unlock()
	return s.save()
}

func (s *StateStore) GetProgress(userID, bookID string) (Progress, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.data.Users[userID]
	if u == nil {
		return Progress{}, false
	}
	p, ok := u.Progress[bookID]
	return p, ok
}

func (s *StateStore) AllProgress(userID string) []Progress {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.data.Users[userID]
	if u == nil {
		return []Progress{}
	}
	out := make([]Progress, 0, len(u.Progress))
	for _, p := range u.Progress {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (s *StateStore) ToggleShelf(userID, bookID string, add bool) (bool, error) {
	s.mu.Lock()
	u := s.userState(userID)
	if add {
		u.Shelf[bookID] = true
	} else {
		delete(u.Shelf, bookID)
	}
	in := u.Shelf[bookID]
	s.mu.Unlock()
	return in, s.save()
}

func (s *StateStore) Shelf(userID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.data.Users[userID]
	if u == nil {
		return []string{}
	}
	out := make([]string, 0, len(u.Shelf))
	for id := range u.Shelf {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (s *StateStore) RegisterHook(h Hook) error {
	s.mu.Lock()
	for i, existing := range s.data.Hooks {
		if existing.URL == h.URL {
			s.data.Hooks[i] = h
			s.mu.Unlock()
			return s.save()
		}
	}
	s.data.Hooks = append(s.data.Hooks, h)
	s.mu.Unlock()
	return s.save()
}

func (s *StateStore) RemoveHook(url string) error {
	s.mu.Lock()
	kept := make([]Hook, 0, len(s.data.Hooks))
	for _, h := range s.data.Hooks {
		if h.URL != url {
			kept = append(kept, h)
		}
	}
	s.data.Hooks = kept
	s.mu.Unlock()
	return s.save()
}

func (s *StateStore) Hooks() []Hook {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Hook, len(s.data.Hooks))
	copy(out, s.data.Hooks)
	return out
}

type communityEvent struct {
	Type      string      `json:"type"`
	UserID    string      `json:"user_id"`
	BookID    string      `json:"book_id"`
	Data      interface{} `json:"data"`
	Timestamp string      `json:"timestamp"`
}

func (s *StateStore) emit(eventType, userID, bookID string, data interface{}) {
	hooks := s.Hooks()
	if len(hooks) == 0 {
		return
	}
	evt := communityEvent{
		Type: eventType, UserID: userID, BookID: bookID,
		Data: data, Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(evt)
	if err != nil {
		return
	}
	for _, h := range hooks {
		matched := false
		for _, e := range h.Events {
			if e == "*" || e == eventType {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		go func(hook Hook, payload []byte) {
			client := &http.Client{Timeout: 5 * time.Second}
			req, err := http.NewRequest(http.MethodPost, hook.URL, bytes.NewReader(payload))
			if err != nil {
				log.Printf("webhook: %v", err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Talebook-Event", eventType)
			if hook.Secret != "" {
				mac := hmac.New(sha256.New, []byte(hook.Secret))
				_, _ = mac.Write(payload)
				req.Header.Set("X-Talebook-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
			}
			resp, err := client.Do(req)
			if err != nil {
				log.Printf("webhook: %s -> %v", hook.URL, err)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			log.Printf("webhook: %s -> %d", hook.URL, resp.StatusCode)
		}(h, body)
	}
}

type leaderRow struct {
	UserID  string  `json:"user_id"`
	Books   int     `json:"books"`
	AvgPct  float64 `json:"avg_percent"`
	Updated string  `json:"updated_at"`
}

func (s *StateStore) Leaderboard() []leaderRow {
	s.mu.RLock()
	rows := make([]leaderRow, 0, len(s.data.Users))
	for uid, u := range s.data.Users {
		if len(u.Progress) == 0 {
			continue
		}
		sum := 0.0
		latest := time.Time{}
		for _, p := range u.Progress {
			sum += p.Percent
			if p.UpdatedAt.After(latest) {
				latest = p.UpdatedAt
			}
		}
		rows = append(rows, leaderRow{
			UserID: uid, Books: len(u.Progress),
			AvgPct:  sum / float64(len(u.Progress)),
			Updated: latest.Format(time.RFC3339),
		})
	}
	s.mu.RUnlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].AvgPct > rows[j].AvgPct })
	return rows
}
