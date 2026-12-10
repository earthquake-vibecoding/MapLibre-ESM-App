package history

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"maplibre-esm-app/backend/internal/webhook"
)

const DefaultMaxEntries = 100

type historyFile struct {
	Items []*webhook.DetectReport `json:"items"`
}

// Store manages detection history with pre-encoded JSON/gzip caches and cursor pagination.
type Store struct {
	mu         sync.RWMutex
	dir        string
	file       string
	maxEntries int
	items      []*webhook.DetectReport
	rawJSON    []byte
	gzipJSON   []byte
}

func NewStore(dir string, maxEntries int) *Store {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	s := &Store{
		dir:        dir,
		file:       filepath.Join(dir, "history-detect.json"),
		maxEntries: maxEntries,
	}
	s.load()
	s.rebuildCacheLocked()
	return s
}

func (s *Store) load() {
	data, err := os.ReadFile(s.file)
	if err != nil {
		return
	}
	var parsed historyFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return
	}
	for _, it := range parsed.Items {
		if it != nil && it.ID != 0 {
			s.items = append(s.items, it)
			if len(s.items) >= s.maxEntries {
				break
			}
		}
	}
}

func (s *Store) rebuildCacheLocked() {
	items := s.items
	if items == nil {
		items = []*webhook.DetectReport{}
	}
	raw, err := json.Marshal(historyFile{Items: items})
	if err != nil {
		return
	}
	s.rawJSON = raw

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(raw)
	_ = gw.Close()
	s.gzipJSON = gzBuf.Bytes()
}

func (s *Store) Items() []*webhook.DetectReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*webhook.DetectReport, len(s.items))
	copy(out, s.items)
	return out
}

func (s *Store) Add(in webhook.DetectInput) *webhook.DetectReport {
	v := webhook.ValidateDetect(in)
	if v == nil {
		return nil
	}
	s.mu.Lock()
	next := make([]*webhook.DetectReport, 0, min(len(s.items)+1, s.maxEntries))
	next = append(next, v)
	for _, it := range s.items {
		if it.ID != v.ID && len(next) < s.maxEntries {
			next = append(next, it)
		}
	}
	s.items = next
	s.rebuildCacheLocked()
	raw := s.rawJSON
	s.mu.Unlock()

	go s.persist(raw)
	return v
}

func (s *Store) persist(raw []byte) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		log.Printf("[History] mkdir failed (memory only): %v", err)
		return
	}
	if err := os.WriteFile(s.file, raw, 0o644); err != nil {
		log.Printf("[History] persist failed (memory only): %v", err)
	}
}

func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cursorStr := q.Get("cursor")
	limitStr := q.Get("limit")

	if cursorStr == "" && limitStr == "" {
		s.mu.RLock()
		raw := s.rawJSON
		gz := s.gzipJSON
		s.mu.RUnlock()
		writeCachedJSON(w, r, raw, gz)
		return
	}

	var cursor int64
	if cursorStr != "" {
		c, err := strconv.ParseInt(cursorStr, 10, 64)
		if err != nil {
			http.Error(w, `{"error":"invalid cursor"}`, http.StatusBadRequest)
			return
		}
		cursor = c
	}
	limit := s.maxEntries
	if limitStr != "" {
		l, err := strconv.Atoi(limitStr)
		if err != nil || l <= 0 {
			http.Error(w, `{"error":"invalid limit"}`, http.StatusBadRequest)
			return
		}
		if l < limit {
			limit = l
		}
	}

	s.mu.RLock()
	items := s.items
	page := make([]*webhook.DetectReport, 0, limit)
	var nextCursor *int64
	for _, it := range items {
		if cursor != 0 && it.ID >= cursor {
			continue
		}
		if len(page) == limit {
			nc := page[len(page)-1].ID
			nextCursor = &nc
			break
		}
		page = append(page, it)
	}
	s.mu.RUnlock()

	resp := map[string]any{"items": page}
	if nextCursor != nil {
		resp["nextCursor"] = *nextCursor
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(resp)
}

func writeCachedJSON(w http.ResponseWriter, r *http.Request, raw, gz []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if len(gz) > 0 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		_, _ = w.Write(gz)
		return
	}
	_, _ = w.Write(raw)
}
