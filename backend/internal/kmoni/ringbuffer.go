package kmoni

import (
	"sync"
)

const RingCapacity = 64

// FrameSlot holds pre-allocated byte slices for a single 14-char timestamp.
type FrameSlot struct {
	Time     [14]byte
	HasTime  bool
	Realtime []byte
	Est      []byte
}

// RingBuffer is a fixed-capacity circular buffer that reuses backing slices.
type RingBuffer struct {
	mu           sync.RWMutex
	slots        [RingCapacity]FrameSlot
	head         int
	count        int
	latestTime   [14]byte
	hasLatest    bool
	optimalDelay int64
}

func NewRingBuffer() *RingBuffer {
	rb := &RingBuffer{optimalDelay: 2000}
	for i := range rb.slots {
		rb.slots[i].Realtime = make([]byte, 0, 32*1024)
		rb.slots[i].Est = make([]byte, 0, 32*1024)
	}
	return rb
}

// Put writes frame bytes into the next slot by reusing existing slice capacity.
func (rb *RingBuffer) Put(timeStr string, realtime, est []byte) {
	if len(timeStr) != 14 {
		return
	}
	rb.mu.Lock()
	defer rb.mu.Unlock()

	idx := rb.head
	slot := &rb.slots[idx]
	copy(slot.Time[:], timeStr)
	slot.HasTime = true
	slot.Realtime = append(slot.Realtime[:0], realtime...)
	slot.Est = append(slot.Est[:0], est...)

	copy(rb.latestTime[:], timeStr)
	rb.hasLatest = true

	rb.head = (rb.head + 1) % RingCapacity
	if rb.count < RingCapacity {
		rb.count++
	}
}

// Get copies the requested image kind into dst (reusing dst's capacity) and returns it.
func (rb *RingBuffer) Get(timeStr string, isEst bool, dst []byte) ([]byte, bool) {
	if len(timeStr) != 14 {
		return dst, false
	}
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	for i := 0; i < rb.count; i++ {
		idx := (rb.head - 1 - i + RingCapacity) % RingCapacity
		slot := &rb.slots[idx]
		if !slot.HasTime {
			continue
		}
		if string(slot.Time[:]) == timeStr {
			src := slot.Realtime
			if isEst {
				src = slot.Est
			}
			if len(src) == 0 {
				return dst, false
			}
			return append(dst[:0], src...), true
		}
	}
	return dst, false
}

// Latest returns the latest 14-char timestamp and optimal delay in ms.
func (rb *RingBuffer) Latest() (string, int64, bool) {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	if !rb.hasLatest {
		return "", rb.optimalDelay, false
	}
	return string(rb.latestTime[:]), rb.optimalDelay, true
}

// ListFrom appends available frame timestamps >= fromTime into dst.
func (rb *RingBuffer) ListFrom(fromTime string, dst []string) []string {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	start := (rb.head - rb.count + RingCapacity) % RingCapacity
	for i := 0; i < rb.count; i++ {
		idx := (start + i) % RingCapacity
		slot := &rb.slots[idx]
		if !slot.HasTime {
			continue
		}
		t := string(slot.Time[:])
		if fromTime == "" || t >= fromTime {
			dst = append(dst, t)
		}
	}
	return dst
}
