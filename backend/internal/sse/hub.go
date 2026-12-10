package sse

import (
	"net/http"
	"sync"
	"time"
)

// Hub manages SSE clients and broadcasts pre-formatted byte slices.
type Hub struct {
	mu      sync.RWMutex
	clients map[chan []byte]struct{}
	scratch []byte
	helloFn func() []byte
}

func NewHub(helloFn func() []byte) *Hub {
	return &Hub{
		clients: make(map[chan []byte]struct{}, 64),
		scratch: make([]byte, 0, 1024),
		helloFn: helloFn,
	}
}

// BroadcastFrame builds a minimal delta SSE frame without fmt or json.Marshal.
func (h *Hub) BroadcastFrame(timeStr string, delayMs int64) {
	h.mu.Lock()
	b := h.scratch[:0]
	b = append(b, "event: frame\ndata: {\"time\":\""...)
	b = append(b, timeStr...)
	b = append(b, "\",\"optimal_delay_ms\":"...)
	b = appendInt(b, delayMs)
	b = append(b, "}\n\n"...)

	// Copy once into an immutable slice shared across all clients.
	msg := make([]byte, len(b))
	copy(msg, b)
	h.scratch = b

	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
			// Drop for slow client to preserve predictability.
		}
	}
	h.mu.Unlock()
}

// BroadcastRaw sends a pre-encoded event payload to all connected clients.
func (h *Hub) BroadcastRaw(event string, jsonData []byte) {
	h.mu.Lock()
	b := h.scratch[:0]
	b = append(b, "event: "...)
	b = append(b, event...)
	b = append(b, "\ndata: "...)
	b = append(b, jsonData...)
	b = append(b, "\n\n"...)

	msg := make([]byte, len(b))
	copy(msg, b)
	h.scratch = b

	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	if h.helloFn != nil {
		if hello := h.helloFn(); len(hello) > 0 {
			_, _ = w.Write([]byte("event: hello\ndata: "))
			_, _ = w.Write(hello)
			_, _ = w.Write([]byte("\n\n"))
			flusher.Flush()
		}
	}

	ch := make(chan []byte, 16)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.clients, ch)
		h.mu.Unlock()
	}()

	ka := time.NewTicker(15 * time.Second)
	defer ka.Stop()
	heartbeat := []byte(": ka\n\n")

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := w.Write(msg); err != nil {
				return
			}
			flusher.Flush()
		case <-ka.C:
			if _, err := w.Write(heartbeat); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func appendInt(dst []byte, v int64) []byte {
	if v == 0 {
		return append(dst, '0')
	}
	if v < 0 {
		dst = append(dst, '-')
		v = -v
	}
	var tmp [20]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = byte('0' + v%10)
		v /= 10
	}
	return append(dst, tmp[i:]...)
}
