package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"maplibre-esm-app/backend/internal/detect"
	"maplibre-esm-app/backend/internal/feed"
	"maplibre-esm-app/backend/internal/history"
	"maplibre-esm-app/backend/internal/kmoni"
	"maplibre-esm-app/backend/internal/seismic"
	"maplibre-esm-app/backend/internal/sse"
	"maplibre-esm-app/backend/internal/webhook"
)

func main() {
	// Predictable memory ceiling; overrideable via GOMEMLIMIT env.
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(64 << 20) // 64 MiB
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	rootDir := findRootDir()
	table, err := seismic.LoadFromReader(bytes.NewReader(seismicTableBytes))
	if err != nil {
		log.Fatalf("failed to load seismic table: %v", err)
	}

	rb := kmoni.NewRingBuffer()
	var hub *sse.Hub
	hub = sse.NewHub(func() []byte {
		t, delay, ok := rb.Latest()
		if !ok {
			return []byte(`{"optimal_delay_ms":2000}`)
		}
		b, _ := json.Marshal(map[string]any{
			"latest_time":      t,
			"optimal_delay_ms": delay,
		})
		return b
	})

	pointsBytes, err := fs.ReadFile(distFS(), "intensity-points-v1.json")
	if err != nil {
		log.Fatalf("failed to read intensity-points-v1.json: %v", err)
	}
	runner, err := detect.NewRunnerFromBytes(pointsBytes)
	if err != nil {
		log.Fatalf("failed to init detect runner: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	notifier := webhook.NewNotifier()

	var gifBuf []byte
	var activeDetectMsg *webhook.DetectMessage
	var detectStartMs int64
	poller := kmoni.NewPoller(rb, func(timeStr string) {
		_, delay, _ := rb.Latest()
		var ok bool
		gifBuf, ok = rb.Get(timeStr, false, gifBuf[:0])
		if ok {
			nowMs := time.Now().UnixMilli()
			if res, err := runner.ProcessGIF(timeStr, gifBuf, nowMs); err == nil {
				hub.BroadcastRaw("frame", runner.EncodeFrameJSON(timeStr, delay))
				if res.Started && res.SoundJindo >= detect.WebhookMinJindo {
					detectStartMs = nowMs
					maxJ := res.SoundJindo
					cnt := float64(res.ActiveCount)
					startF := float64(nowMs)
					endF := float64(nowMs)
					var center []float64
					if res.HasNewCenter {
						center = []float64{res.NewEventCenter[0], res.NewEventCenter[1]}
					}
					in := webhook.DetectInput{
						MaxJindo:   &maxJ,
						Count:      &cnt,
						Start:      &startF,
						End:        &endF,
						Center:     center,
						ScaleLabel: jindoLabel(maxJ),
						Color:      jindoColor(maxJ),
					}
					go func() {
						if msg := notifier.SendDetectStart(ctx, in, nil); msg != nil {
							activeDetectMsg = msg
						}
					}()
				} else if res.Ended && res.EndedEpisode.MaxJindo >= detect.WebhookMinJindo && activeDetectMsg != nil {
					ep := res.EndedEpisode
					maxJ := ep.MaxJindo
					cnt := float64(ep.Count)
					startF := float64(ep.Start)
					if startF == 0 {
						startF = float64(detectStartMs)
					}
					endF := float64(ep.End)
					if endF == 0 {
						endF = float64(nowMs)
					}
					msg := activeDetectMsg
					activeDetectMsg = nil
					in := webhook.DetectInput{
						MaxJindo:   &maxJ,
						Count:      &cnt,
						Start:      &startF,
						End:        &endF,
						Center:     []float64{ep.Center[0], ep.Center[1]},
						ScaleLabel: jindoLabel(maxJ),
						Color:      jindoColor(maxJ),
					}
					go func() {
						notifier.SendDetectFinal(ctx, in, nil, msg)
					}()
				}
				return
			}
		}
		hub.BroadcastFrame(timeStr, delay)
	})

	go poller.Start(ctx)
	historyStore := history.NewStore(filepath.Join(rootDir, "data"), history.DefaultMaxEntries)
	p2pHistory := history.NewP2PHistoryHandler()
	lgStore := feed.NewLgStore()
	p2pHistory.SetLgAttacher(lgStore.AttachToP2PJSON)

	feed.StartEEWFeed(ctx, hub, notifier)
	feed.StartP2PFeed(ctx, hub, notifier)
	feed.StartJMALgFeed(ctx, hub, lgStore)

	mux := http.NewServeMux()
	mux.Handle("/api/seismic-data", table)
	mux.Handle("/api/events", hub)
	mux.Handle("GET /api/history", historyStore)
	mux.Handle("GET /api/p2p-history", p2pHistory)

	mux.HandleFunc("GET /api/latest-time", func(w http.ResponseWriter, r *http.Request) {
		t, delay, ok := rb.Latest()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if !ok {
			_, _ = w.Write([]byte(`{"latest_time":null,"optimal_delay_ms":2000}`))
			return
		}
		var b [128]byte
		out := append(b[:0], `{"latest_time":"`...)
		out = append(out, t...)
		out = append(out, `","optimal_delay_ms":`...)
		out = strconv.AppendInt(out, delay, 10)
		out = append(out, '}')
		_, _ = w.Write(out)
	})

	mux.HandleFunc("GET /api/frame-history", func(w http.ResponseWriter, r *http.Request) {
		from := r.URL.Query().Get("from")
		var times [kmoni.RingCapacity]string
		list := rb.ListFrom(from, times[:0])
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		out := make([]byte, 0, 512)
		out = append(out, `{"frames":[`...)
		for i, t := range list {
			if i > 0 {
				out = append(out, ',')
			}
			out = append(out, `{"time":"`...)
			out = append(out, t...)
			out = append(out, `"}`...)
		}
		out = append(out, `]}`...)
		_, _ = w.Write(out)
	})

	mux.HandleFunc("GET /api/realtime-img", func(w http.ResponseWriter, r *http.Request) {
		rb.ServeImage(w, r, false)
	})
	mux.HandleFunc("GET /api/estshindo-img", func(w http.ResponseWriter, r *http.Request) {
		rb.ServeImage(w, r, true)
	})

	// Static embedded dist/ serving with immutable cache for hashed assets.
	fs := http.FileServer(http.FS(distFS()))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("Go backend listening on :%s", port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
}

func jindoLabel(j float64) string {
	switch {
	case j >= 6.5:
		return "7"
	case j >= 6.0:
		return "6+"
	case j >= 5.5:
		return "6-"
	case j >= 5.0:
		return "5+"
	case j >= 4.5:
		return "5-"
	case j >= 3.5:
		return "4"
	case j >= 2.5:
		return "3"
	case j >= 1.5:
		return "2"
	case j >= 0.5:
		return "1"
	default:
		return "0"
	}
}

func jindoColor(j float64) string {
	switch {
	case j >= 5.5:
		return "#e74c3c"
	case j >= 4.5:
		return "#e67e22"
	case j >= 2.5:
		return "#f1c40f"
	default:
		return "#3498db"
	}
}

func findRootDir() string {
	wd, _ := os.Getwd()
	if _, err := os.Stat(filepath.Join(wd, "data", "tjma2020a.-00000")); err == nil {
		return wd
	}
	parent := filepath.Dir(wd)
	if _, err := os.Stat(filepath.Join(parent, "data", "tjma2020a.-00000")); err == nil {
		return parent
	}
	return wd
}
