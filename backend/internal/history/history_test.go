package history

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"maplibre-esm-app/backend/internal/webhook"
)

func fptr(v float64) *float64 { return &v }

func TestStoreGzipAndCursorPagination(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir, 10)

	for _, ts := range []float64{1000, 2000, 3000} {
		if s.Add(webhook.DetectInput{
			MaxJindo: fptr(2.5),
			Count:    fptr(5),
			Start:    fptr(ts),
			End:      fptr(ts + 500),
		}) == nil {
			t.Fatalf("failed to add entry %v", ts)
		}
	}

	// Test pre-encoded gzip response
	req := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)

	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip encoding, got %q", rec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gr.Close()
	raw, _ := io.ReadAll(gr)
	var full historyFile
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(full.Items) != 3 || full.Items[0].ID != 3000 {
		t.Fatalf("unexpected items: %+v", full.Items)
	}

	// Test cursor pagination
	req2 := httptest.NewRequest(http.MethodGet, "/api/history?cursor=3000&limit=1", nil)
	rec2 := httptest.NewRecorder()
	s.ServeHTTP(rec2, req2)
	var page struct {
		Items      []*webhook.DetectReport `json:"items"`
		NextCursor *int64                  `json:"nextCursor"`
	}
	if err := json.NewDecoder(rec2.Body).Decode(&page); err != nil {
		t.Fatalf("decode page: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != 2000 || page.NextCursor == nil || *page.NextCursor != 2000 {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestP2PHistoryCacheAndGzip(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"code":551}]`))
	}))
	defer upstream.Close()

	h := NewP2PHistoryHandler()
	h.baseURL = upstream.URL + "?offset="

	req1 := httptest.NewRequest(http.MethodGet, "/api/p2p-history?offset=0", nil)
	req1.Header.Set("Accept-Encoding", "gzip")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || rec1.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected 200 gzip, got %d %q", rec1.Code, rec1.Header().Get("Content-Encoding"))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/p2p-history?offset=0", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Body.String() != `[{"code":551}]` {
		t.Fatalf("expected cached body, got %d %q", rec2.Code, rec2.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", hits.Load())
	}
}
