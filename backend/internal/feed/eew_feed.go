package feed

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"sync"

	"maplibre-esm-app/backend/internal/sse"
	"maplibre-esm-app/backend/internal/webhook"
)

const wolfxWS = "wss://ws-api.wolfx.jp/jma_eew"

var nonDigitsRe = regexp.MustCompile(`[^\d]`)

type wolfxMsg struct {
	Type          string   `json:"type"`
	EventID       string   `json:"EventID"`
	Title         string   `json:"Title"`
	Hypocenter    string   `json:"Hypocenter"`
	CodeType      string   `json:"CodeType"`
	IsCancel      bool     `json:"isCancel"`
	IsSimulation  bool     `json:"isSimulation"`
	Serial        *float64 `json:"Serial"`
	OriginTime    string   `json:"OriginTime"`
	AnnouncedTime string   `json:"AnnouncedTime"`
	Magunitude    *float64 `json:"Magunitude"`
	Magnitude     *float64 `json:"Magnitude"`
	Depth         any      `json:"Depth"`
	MaxIntensity  string   `json:"MaxIntensity"`
	IsWarn        bool     `json:"isWarn"`
	IsFinal       bool     `json:"isFinal"`
}

func StartEEWFeed(ctx context.Context, hub *sse.Hub, notifier *webhook.Notifier) {
	var nonceMu sync.Mutex
	eewNonces := make(map[string]string)

	go ConnectWithBackoff(ctx, wolfxWS, "EEW", func(raw []byte) {
		handleWolfxMessage(ctx, raw, hub, notifier, &nonceMu, eewNonces)
	})
}

func handleWolfxMessage(ctx context.Context, raw []byte, hub *sse.Hub, notifier *webhook.Notifier, nonceMu *sync.Mutex, eewNonces map[string]string) {
	var msg wolfxMsg
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	if msg.Type != "jma_eew" && msg.Title == "" && msg.Hypocenter == "" && msg.CodeType != "EEW" {
		return
	}

	if hub != nil {
		wrapped := make([]byte, 0, len(raw)+24)
		wrapped = append(wrapped, `{"kind":"wolfx","data":`...)
		wrapped = append(wrapped, raw...)
		wrapped = append(wrapped, '}')
		hub.BroadcastRaw("eew", wrapped)
	}

	if notifier == nil || msg.IsCancel || msg.IsSimulation {
		return
	}
	origin := msg.OriginTime
	if origin == "" {
		origin = msg.AnnouncedTime
	}
	mag := msg.Magunitude
	if mag == nil {
		mag = msg.Magnitude
	}
	depthVal := parseDepth(msg.Depth)

	key := msg.EventID
	if key == "" {
		key = origin
	}

	go func() {
		nonceMu.Lock()
		n := eewNonces[key]
		nonceMu.Unlock()

		newN, ok := notifier.SendEewReport(ctx, webhook.EewInput{
			EventID:      msg.EventID,
			Serial:       msg.Serial,
			OriginTime:   origin,
			Hypocenter:   msg.Hypocenter,
			Mag:          mag,
			Depth:        &depthVal,
			MaxIntensity: msg.MaxIntensity,
			IsWarn:       msg.IsWarn,
			IsFinal:      msg.IsFinal,
			Nonce:        n,
		})
		if ok && newN != "" {
			nonceMu.Lock()
			eewNonces[key] = newN
			nonceMu.Unlock()
		}
	}()
}

func parseDepth(v any) float64 {
	switch d := v.(type) {
	case float64:
		return d
	case string:
		cleaned := nonDigitsRe.ReplaceAllString(d, "")
		if cleaned == "" {
			return 0
		}
		n, _ := strconv.Atoi(cleaned)
		return float64(n)
	default:
		return 0
	}
}
