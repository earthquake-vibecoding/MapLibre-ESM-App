package feed

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"maplibre-esm-app/backend/internal/sse"
)

const (
	jmaEqvolFeedURL     = "https://www.data.jma.go.jp/developer/xml/feed/eqvol.xml"
	jmaEqvolLongFeedURL = "https://www.data.jma.go.jp/developer/xml/feed/eqvol_l.xml"
	jmaPollInterval     = 60 * time.Second
)

type LgArea struct {
	Pref     string `json:"pref"`
	Area     string `json:"area"`
	MaxLgInt string `json:"maxLgInt"`
}

type LgQuakeData struct {
	EventID    string   `json:"eventId"`
	OriginTime string   `json:"originTime"`
	MaxLgInt   string   `json:"maxLgInt"`
	Areas      []LgArea `json:"areas,omitempty"`
}

// LgStore caches recent JMA VXSE62 long-period ground motion observations.
type LgStore struct {
	mu      sync.RWMutex
	byKey   map[string]LgQuakeData
	order   []string
	maxKeep int
}

func NewLgStore() *LgStore {
	return &LgStore{
		byKey:   make(map[string]LgQuakeData),
		maxKeep: 100,
	}
}

func normalizeOriginKey(s string) string {
	// Normalize both "2006/01/02 15:04:05" and "2006-01-02T15:04:05+09:00" to "2006-01-02 15:04"
	s = strings.TrimSpace(s)
	if len(s) >= 16 {
		b := []byte(s[:16])
		if b[4] == '/' {
			b[4] = '-'
		}
		if b[7] == '/' {
			b[7] = '-'
		}
		if b[10] == 'T' {
			b[10] = ' '
		}
		return string(b)
	}
	return s
}

func (s *LgStore) Put(d LgQuakeData) {
	key := normalizeOriginKey(d.OriginTime)
	if key == "" {
		key = d.EventID
	}
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byKey[key]; !exists {
		s.order = append(s.order, key)
		if len(s.order) > s.maxKeep {
			old := s.order[0]
			s.order = s.order[1:]
			delete(s.byKey, old)
		}
	}
	s.byKey[key] = d
}

func parseAnyOriginTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	layouts := []string{
		time.RFC3339,
		"2006/01/02 15:04:05",
		"2006-01-02 15:04:05",
		"2006/01/02 15:04",
		"2006-01-02 15:04",
	}
	jst := time.FixedZone("JST", 9*3600)
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, jst); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (s *LgStore) GetByOriginTime(originTime string) (LgQuakeData, bool) {
	key := normalizeOriginKey(originTime)
	if key == "" {
		return LgQuakeData{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d, ok := s.byKey[key]; ok {
		return d, true
	}
	target, ok := parseAnyOriginTime(originTime)
	if !ok {
		return LgQuakeData{}, false
	}
	for _, d := range s.byKey {
		if dt, ok := parseAnyOriginTime(d.OriginTime); ok {
			diff := target.Sub(dt)
			if diff < 0 {
				diff = -diff
			}
			if diff <= 2*time.Minute {
				return d, true
			}
		}
	}
	return LgQuakeData{}, false
}

func (s *LgStore) AttachToP2PJSON(raw []byte) []byte {
	s.mu.RLock()
	empty := len(s.byKey) == 0
	s.mu.RUnlock()
	if empty {
		return raw
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return raw
	}
	changed := false
	for _, item := range items {
		eq, ok := item["earthquake"].(map[string]any)
		if !ok {
			continue
		}
		t, _ := eq["time"].(string)
		if lg, found := s.GetByOriginTime(t); found {
			item["lgQuake"] = lg
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	return out
}

type atomFeed struct {
	Entries []struct {
		ID    string `xml:"id"`
		Title string `xml:"title"`
		Link  struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

type vxse62Report struct {
	Head struct {
		EventID string `xml:"EventID"`
	} `xml:"Head"`
	Body struct {
		Earthquake struct {
			OriginTime string `xml:"OriginTime"`
		} `xml:"Earthquake"`
		Intensity struct {
			Observation struct {
				MaxLgInt string `xml:"MaxLgInt"`
				Prefs    []struct {
					Name  string `xml:"Name"`
					Areas []struct {
						Name     string `xml:"Name"`
						MaxLgInt string `xml:"MaxLgInt"`
					} `xml:"Area"`
				} `xml:"Pref"`
			} `xml:"Observation"`
		} `xml:"Intensity"`
	} `xml:"Body"`
}

func ParseVXSE62(raw []byte) (LgQuakeData, bool) {
	var doc vxse62Report
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return LgQuakeData{}, false
	}
	obs := doc.Body.Intensity.Observation
	if obs.MaxLgInt == "" {
		return LgQuakeData{}, false
	}
	var areas []LgArea
	for _, p := range obs.Prefs {
		for _, a := range p.Areas {
			if a.MaxLgInt != "" {
				areas = append(areas, LgArea{
					Pref:     p.Name,
					Area:     a.Name,
					MaxLgInt: a.MaxLgInt,
				})
			}
		}
	}
	return LgQuakeData{
		EventID:    strings.TrimSpace(doc.Head.EventID),
		OriginTime: strings.TrimSpace(doc.Body.Earthquake.OriginTime),
		MaxLgInt:   strings.TrimSpace(obs.MaxLgInt),
		Areas:      areas,
	}, true
}

func StartJMALgFeed(ctx context.Context, hub *sse.Hub, store *LgStore) {
	client := &http.Client{Timeout: 10 * time.Second}
	seen := make(map[string]struct{})
	var etag, lastMod string

	pollFeed := func(feedURL string, useCache bool, broadcast bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
		if err != nil {
			return
		}
		if useCache {
			if etag != "" {
				req.Header.Set("If-None-Match", etag)
			}
			if lastMod != "" {
				req.Header.Set("If-Modified-Since", lastMod)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotModified || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return
		}
		if useCache {
			if v := resp.Header.Get("ETag"); v != "" {
				etag = v
			}
			if v := resp.Header.Get("Last-Modified"); v != "" {
				lastMod = v
			}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return
		}
		var feed atomFeed
		if err := xml.Unmarshal(body, &feed); err != nil {
			return
		}
		for i := len(feed.Entries) - 1; i >= 0; i-- {
			e := feed.Entries[i]
			href := e.Link.Href
			if href == "" {
				continue
			}
			if !strings.Contains(href, "VXSE62") && !strings.Contains(e.Title, "長周期地震動") {
				continue
			}
			if _, ok := seen[href]; ok {
				continue
			}
			seen[href] = struct{}{}

			xReq, err := http.NewRequestWithContext(ctx, http.MethodGet, href, nil)
			if err != nil {
				continue
			}
			xResp, err := client.Do(xReq)
			if err != nil {
				continue
			}
			xBody, err := io.ReadAll(io.LimitReader(xResp.Body, 4<<20))
			xResp.Body.Close()
			if err != nil || xResp.StatusCode < 200 || xResp.StatusCode >= 300 {
				continue
			}
			if data, ok := ParseVXSE62(xBody); ok {
				if store != nil {
					store.Put(data)
				}
				if broadcast && hub != nil {
					if b, err := json.Marshal(data); err == nil {
						hub.BroadcastRaw("lg_quake", b)
					}
				}
			}
		}
	}

	go func() {
		pollFeed(jmaEqvolLongFeedURL, false, false)
		pollFeed(jmaEqvolFeedURL, true, true)
		ticker := time.NewTicker(jmaPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pollFeed(jmaEqvolFeedURL, true, true)
			}
		}
	}()
	log.Printf("[JMA-LG] started VXSE62 poller")
}
