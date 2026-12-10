package feed

import (
	"context"
	"encoding/json"
	"sync"

	"maplibre-esm-app/backend/internal/sse"
	"maplibre-esm-app/backend/internal/webhook"
)

const p2pWS = "wss://api.p2pquake.net/v2/ws"

type p2pMsg struct {
	Code       int      `json:"code"`
	Serial     *float64 `json:"Serial"`
	Earthquake struct {
		OriginTime string `json:"originTime"`
		Hypocenter struct {
			Name      string  `json:"name"`
			Magnitude float64 `json:"magnitude"`
			Depth     float64 `json:"depth"`
		} `json:"hypocenter"`
	} `json:"earthquake"`
	Areas []struct {
		ScaleFrom int `json:"scaleFrom"`
	} `json:"areas"`
}

var p2pLevels = []struct {
	min   int
	short string
}{
	{70, "7"},
	{60, "6強"},
	{55, "6弱"},
	{50, "5強"},
	{45, "5弱"},
	{40, "4"},
	{30, "3"},
	{20, "2"},
	{10, "1"},
}

func p2pShortAtLeast(scale int) string {
	for _, lvl := range p2pLevels {
		if scale >= lvl.min {
			return lvl.short
		}
	}
	return "0"
}

func StartP2PFeed(ctx context.Context, hub *sse.Hub, notifier *webhook.Notifier) {
	var nonceMu sync.Mutex
	var eewNonce string

	go ConnectWithBackoff(ctx, p2pWS, "P2P", func(raw []byte) {
		handleP2PMessage(ctx, raw, hub, notifier, &nonceMu, &eewNonce)
	})
}

func handleP2PMessage(ctx context.Context, raw []byte, hub *sse.Hub, notifier *webhook.Notifier, nonceMu *sync.Mutex, eewNonce *string) {
	var msg p2pMsg
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	switch msg.Code {
	case 551:
		if hub != nil {
			hub.BroadcastRaw("quake", raw)
		}
	case 556:
		if hub != nil {
			wrapped := make([]byte, 0, len(raw)+22)
			wrapped = append(wrapped, `{"kind":"p2p","data":`...)
			wrapped = append(wrapped, raw...)
			wrapped = append(wrapped, '}')
			hub.BroadcastRaw("eew", wrapped)
		}
		if notifier == nil {
			return
		}
		maxScale := 0
		for _, a := range msg.Areas {
			if a.ScaleFrom > maxScale {
				maxScale = a.ScaleFrom
			}
		}
		hypo := msg.Earthquake.Hypocenter.Name
		if hypo == "" {
			hypo = "不明"
		}
		mag := msg.Earthquake.Hypocenter.Magnitude
		depth := msg.Earthquake.Hypocenter.Depth
		origin := msg.Earthquake.OriginTime
		maxInt := p2pShortAtLeast(maxScale)

		go func() {
			nonceMu.Lock()
			n := *eewNonce
			nonceMu.Unlock()

			newN, ok := notifier.SendEewReport(ctx, webhook.EewInput{
				Serial:       msg.Serial,
				OriginTime:   origin,
				Hypocenter:   hypo,
				Mag:          &mag,
				Depth:        &depth,
				MaxIntensity: maxInt,
				Nonce:        n,
			})
			if ok && newN != "" {
				nonceMu.Lock()
				*eewNonce = newN
				nonceMu.Unlock()
			}
		}()
	}
}
