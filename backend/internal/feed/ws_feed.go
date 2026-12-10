package feed

import (
	"context"
	"log"
	"math"
	"time"

	"github.com/coder/websocket"
)

const (
	wsBaseDelay = 5 * time.Second
	wsMaxDelay  = 30 * time.Second
	wsMult      = 1.5
)

// ConnectWithBackoff maintains a WebSocket connection with exponential backoff (5s -> 30s x1.5).
func ConnectWithBackoff(ctx context.Context, wsURL, name string, onMessage func([]byte)) {
	delay := wsBaseDelay
	for {
		if ctx.Err() != nil {
			return
		}
		conn, _, err := websocket.Dial(ctx, wsURL, nil)
		if err == nil {
			delay = wsBaseDelay
			log.Printf("[%s] WS connected", name)
			conn.SetReadLimit(1 << 20) // 1 MiB
			for {
				_, data, readErr := conn.Read(ctx)
				if readErr != nil {
					break
				}
				onMessage(data)
			}
			_ = conn.Close(websocket.StatusNormalClosure, "")
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		next := time.Duration(math.Round(float64(delay) * wsMult))
		if next > wsMaxDelay {
			next = wsMaxDelay
		}
		delay = next
	}
}
