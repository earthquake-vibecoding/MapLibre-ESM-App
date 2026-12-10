package seismic

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// Entry is a pointer-free value type so GC skips scanning the slice.
type Entry struct {
	Distance float64 `json:"distance"`
	PTime    float64 `json:"pTime"`
	STime    float64 `json:"sTime"`
}

// Table holds pre-serialized and pre-compressed seismic travel-time data.
type Table struct {
	rawJSON  []byte
	gzipJSON []byte
	etag     string
}

// Load parses tjma2020a.-00000 once, pre-encodes JSON + gzip, and drops temp maps.
func Load(path string) (*Table, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return LoadFromReader(f)
}

// LoadFromReader parses tjma2020a.-00000 from an io.Reader once, pre-encodes JSON + gzip, and drops temp maps.
func LoadFromReader(r io.Reader) (*Table, error) {
	grouped := make(map[string][]Entry, 64)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 6 || fields[0] != "P" || fields[2] != "S" {
			continue
		}
		pTime, err1 := strconv.ParseFloat(fields[1], 64)
		sTime, err2 := strconv.ParseFloat(fields[3], 64)
		dist, err3 := strconv.ParseFloat(fields[5], 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		depth := fields[4]
		grouped[depth] = append(grouped[depth], Entry{
			Distance: dist,
			PTime:    pTime,
			STime:    sTime,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	raw, err := json.Marshal(grouped)
	if err != nil {
		return nil, err
	}

	var gzBuf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}

	sum := sha256.Sum256(raw)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`

	// Release temporary parsing map immediately.
	grouped = nil
	runtime.GC()

	return &Table{
		rawJSON:  raw,
		gzipJSON: gzBuf.Bytes(),
		etag:     etag,
	}, nil
}

// ServeHTTP serves pre-encoded bytes with ETag 304 support and zero per-request allocations.
func (t *Table) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("If-None-Match") == t.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("ETag", t.etag)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Vary", "Accept-Encoding")

	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(t.gzipJSON)))
		_, _ = w.Write(t.gzipJSON)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(t.rawJSON)))
	_, _ = w.Write(t.rawJSON)
}
