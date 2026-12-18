package history

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	p2pHistoryBase = "https://api.p2pquake.net/v2/history?codes=551&limit=100&offset="
	p2pCacheTTL    = 30 * time.Second
)

type p2pCacheEntry struct {
	at     time.Time
	offset string
	raw    []byte
	gz     []byte
}

// P2PHistoryHandler proxies P2PQuake history with a 30s pre-encoded gzip cache.
type P2PHistoryHandler struct {
	mu       sync.RWMutex
	cache    *p2pCacheEntry
	client   *http.Client
	baseURL  string
	attachLg func([]byte) []byte
}

func (h *P2PHistoryHandler) SetLgAttacher(fn func([]byte) []byte) {
	h.attachLg = fn
}

func NewP2PHistoryHandler() *P2PHistoryHandler {
	return &P2PHistoryHandler{
		client:  &http.Client{Timeout: 5 * time.Second},
		baseURL: p2pHistoryBase,
	}
}

func (h *P2PHistoryHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	offset := r.URL.Query().Get("offset")
	if offset == "" {
		offset = "0"
	}
	w.Header().Set("Cache-Control", "public, max-age=30, s-maxage=30")

	now := time.Now()
	h.mu.RLock()
	c := h.cache
	h.mu.RUnlock()
	if c != nil && c.offset == offset && now.Sub(c.at) < p2pCacheTTL {
		writeCachedJSON(w, r, c.raw, c.gz)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, h.baseURL+url.QueryEscape(offset), nil)
	if err != nil {
		http.Error(w, `{"error":"p2p history fetch failed"}`, http.StatusGatewayTimeout)
		return
	}
	resp, err := h.client.Do(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error":"p2p history fetch failed"}`))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error":"p2p history fetch failed"}`))
		return
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error":"p2p history fetch failed"}`))
		return
	}
	if h.attachLg != nil {
		raw = h.attachLg(raw)
	}

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(raw)
	_ = gw.Close()

	entry := &p2pCacheEntry{at: now, offset: offset, raw: raw, gz: gzBuf.Bytes()}
	h.mu.Lock()
	h.cache = entry
	h.mu.Unlock()

	writeCachedJSON(w, r, entry.raw, entry.gz)
}
