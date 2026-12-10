package kmoni

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var bufPool = sync.Pool{
	New: func() any {
		b := bytes.NewBuffer(make([]byte, 0, 32*1024))
		return b
	},
}

// Poller fetches kmoni frames at 1Hz into a fixed RingBuffer.
type Poller struct {
	rb     *RingBuffer
	client *http.Client
	onTick func(timeStr string)
}

func NewPoller(rb *RingBuffer, onTick func(timeStr string)) *Poller {
	return &Poller{
		rb: rb,
		client: &http.Client{
			Timeout: 2500 * time.Millisecond,
		},
		onTick: onTick,
	}
}

func (p *Poller) Start(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			p.pollOnce(ctx, now)
		}
	}
}

func (p *Poller) pollOnce(ctx context.Context, now time.Time) {
	// Kmoni JST timestamp with 2s safety offset.
	jst := now.UTC().Add(9*time.Hour - 2*time.Second)
	timeStr := jst.Format("20060102150405")
	dateStr := timeStr[:8]

	rtURL := "http://www.kmoni.bosai.go.jp/data/map_img/RealTimeImg/jma_s/" + dateStr + "/" + timeStr + ".jma_s.gif"
	estURL := "http://www.kmoni.bosai.go.jp/data/map_img/EstShindoImg/eew/" + dateStr + "/" + timeStr + ".eew.gif"

	rtBytes := p.fetchPooled(ctx, rtURL)
	estBytes := p.fetchPooled(ctx, estURL)
	if len(rtBytes) > 0 || len(estBytes) > 0 {
		p.rb.Put(timeStr, rtBytes, estBytes)
		if p.onTick != nil {
			p.onTick(timeStr)
		}
	}
}

func (p *Poller) fetchPooled(ctx context.Context, url string) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer bufPool.Put(buf)

	if _, err := io.Copy(buf, io.LimitReader(resp.Body, 512*1024)); err != nil {
		return nil
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out
}

// ValidTime validates a 14-digit timestamp without regex or heap allocations.
func ValidTime(s string) bool {
	if len(s) != 14 {
		return false
	}
	for i := 0; i < 14; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ServeImage writes cached GIF/PNG bytes using a pooled buffer.
func (rb *RingBuffer) ServeImage(w http.ResponseWriter, r *http.Request, isEst bool) {
	t := r.URL.Query().Get("time")
	if !ValidTime(t) {
		http.Error(w, `{"error":"Invalid time parameter"}`, http.StatusBadRequest)
		return
	}
	buf := bufPool.Get().(*bytes.Buffer)
	defer bufPool.Put(buf)

	data, ok := rb.Get(t, isEst, buf.Bytes()[:0])
	if !ok {
		http.Error(w, `{"error":"Frame not found"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/gif")
	w.Header().Set("X-Frame-Source", "buffer")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
