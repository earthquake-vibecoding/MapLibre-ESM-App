package webhook

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	detectCooldown = 60 * time.Second
	eewCooldown    = 60 * time.Second
)

var (
	hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	digitsRe   = regexp.MustCompile(`^\d+$`)
	jstZone    = time.FixedZone("JST", 9*3600)
)

type DetectTop struct {
	Name   string   `json:"name"`
	Region string   `json:"region"`
	Jindo  *float64 `json:"jindo"`
}

type DetectReport struct {
	ID         int64      `json:"id"`
	MaxJindo   float64    `json:"maxJindo"`
	Count      int        `json:"count"`
	Start      int64      `json:"start"`
	End        int64      `json:"end"`
	Center     []float64  `json:"center"`
	ScaleLabel string     `json:"scaleLabel"`
	Color      int        `json:"color"`
	Top        *DetectTop `json:"top"`
}

type DetectInput struct {
	MaxJindo   *float64   `json:"maxJindo"`
	Count      *float64   `json:"count"`
	Start      *float64   `json:"start"`
	End        *float64   `json:"end"`
	Center     []float64  `json:"center"`
	ScaleLabel string     `json:"scaleLabel"`
	Color      string     `json:"color"`
	Top        *DetectTop `json:"top"`
}

type EewInput struct {
	EventID      string   `json:"eventId,omitempty"`
	Serial       *float64 `json:"serial"`
	OriginTime   string   `json:"originTime"`
	Hypocenter   string   `json:"hypocenter"`
	Mag          *float64 `json:"mag"`
	Depth        *float64 `json:"depth"`
	MaxIntensity string   `json:"maxIntensity"`
	IsWarn       bool     `json:"isWarn"`
	IsFinal      bool     `json:"isFinal"`
	Nonce        string   `json:"nonce,omitempty"`
}

type EewReport struct {
	EventID      string
	Serial       int
	OriginTime   string
	Hypocenter   string
	Mag          *float64
	Depth        *float64
	MaxIntensity string
	IsWarn       bool
	IsFinal      bool
}

type DetectMessage struct {
	ID    string
	Nonce string
}

type eewMessage struct {
	ID          string
	OriginTime  string
	Nonce       string
	CooldownEnd time.Time
}

// Notifier sends Discord webhook alerts with cooldown and PATCH merging.
type Notifier struct {
	mu                sync.Mutex
	webhookURL        string
	detectCooldownEnd time.Time
	lastDetect        *DetectMessage
	eewByEvent        map[string]*eewMessage
}

func NewNotifier() *Notifier {
	u := strings.TrimSpace(os.Getenv("WEBHOOK_URL"))
	if u == "" {
		u = readDotEnvKey(".env", "WEBHOOK_URL")
	}
	return &Notifier{webhookURL: u}
}

func readDotEnvKey(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		return strings.Trim(v, `"'`)
	}
	return ""
}

func NewNotifierWithURL(url string) *Notifier {
	return &Notifier{webhookURL: strings.TrimSpace(url)}
}

func newNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func trimMax(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func finite(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0)
}

func ValidateDetect(in DetectInput) *DetectReport {
	if !finite(in.MaxJindo) || !finite(in.Count) || !finite(in.Start) || !finite(in.End) {
		return nil
	}
	var center []float64
	if len(in.Center) == 2 && !math.IsNaN(in.Center[0]) && !math.IsNaN(in.Center[1]) {
		center = []float64{in.Center[0], in.Center[1]}
	}
	label := trimMax(in.ScaleLabel, 8)
	if label == "" {
		label = "불명"
	}
	color := 0x95a5a6
	if hexColorRe.MatchString(in.Color) {
		if c, err := strconv.ParseInt(in.Color[1:], 16, 32); err == nil {
			color = int(c)
		}
	}
	var top *DetectTop
	if in.Top != nil {
		if name := trimMax(in.Top.Name, 60); name != "" {
			var jindo *float64
			if finite(in.Top.Jindo) {
				v := *in.Top.Jindo
				jindo = &v
			}
			top = &DetectTop{Name: name, Region: trimMax(in.Top.Region, 60), Jindo: jindo}
		}
	}
	start := int64(*in.Start)
	return &DetectReport{
		ID:         start,
		MaxJindo:   *in.MaxJindo,
		Count:      int(math.Floor(*in.Count)),
		Start:      start,
		End:        int64(*in.End),
		Center:     center,
		ScaleLabel: label,
		Color:      color,
		Top:        top,
	}
}

func BuildDetectEmbed(v *DetectReport) map[string]any {
	fields := make([]map[string]any, 0, 6)
	if v.Top != nil {
		val := strings.TrimSpace(v.Top.Region + " " + v.Top.Name)
		if v.Top.Jindo != nil {
			val = fmt.Sprintf("%s 계측 %.1f", val, *v.Top.Jindo)
		}
		fields = append(fields, map[string]any{"name": "감지 격자 관측소", "value": strings.TrimSpace(val), "inline": false})
	}
	fields = append(fields,
		map[string]any{"name": "최대 진도", "value": fmt.Sprintf("**%s** (계측 %.1f)", v.ScaleLabel, v.MaxJindo), "inline": true},
		map[string]any{"name": "데이터 소스", "value": "강진모니터(K-moni)", "inline": true},
	)
	if len(v.Center) == 2 {
		fields = append(fields, map[string]any{"name": "중심(위도, 경도)", "value": fmt.Sprintf("%.2f, %.2f", v.Center[1], v.Center[0]), "inline": true})
	}
	startHMS := time.UnixMilli(v.Start).In(jstZone).Format("15:04:05")
	endHMS := time.UnixMilli(v.End).In(jstZone).Format("15:04:05")
	fields = append(fields,
		map[string]any{"name": "감지 관측소", "value": fmt.Sprintf("%d개소", v.Count), "inline": true},
		map[string]any{"name": "시각 (JST)", "value": fmt.Sprintf("%s ~ %s", startHMS, endHMS), "inline": false},
	)
	return map[string]any{
		"title":       "🚨 흔들림 감지",
		"description": "관측망(kmoni)에서 실시간 흔들림이 감지되었습니다.",
		"color":       v.Color,
		"fields":      fields,
		"timestamp":   time.UnixMilli(v.End).UTC().Format(time.RFC3339),
	}
}

func ValidateEew(in EewInput) *EewReport {
	hypo := trimMax(in.Hypocenter, 120)
	origin := trimMax(in.OriginTime, 40)
	if hypo == "" || origin == "" {
		return nil
	}
	serial := 1
	if finite(in.Serial) {
		serial = int(*in.Serial)
	}
	var mag, depth *float64
	if finite(in.Mag) {
		v := *in.Mag
		mag = &v
	}
	if finite(in.Depth) {
		v := *in.Depth
		depth = &v
	}
	return &EewReport{
		EventID:      trimMax(in.EventID, 64),
		Serial:       serial,
		OriginTime:   origin,
		Hypocenter:   hypo,
		Mag:          mag,
		Depth:        depth,
		MaxIntensity: trimMax(in.MaxIntensity, 8),
		IsWarn:       in.IsWarn,
		IsFinal:      in.IsFinal,
	}
}

func BuildEewEmbed(e *EewReport) map[string]any {
	tag := "예보"
	if e.IsFinal {
		tag = "최종보"
	} else if e.IsWarn {
		tag = "경보"
	}
	color := 0x5d6d7e
	if e.IsWarn {
		color = 0xe74c3c
	}
	magStr := "-"
	if e.Mag != nil {
		magStr = fmt.Sprintf("M%g", *e.Mag)
	}
	depthStr := "-"
	if e.Depth != nil {
		depthStr = fmt.Sprintf("%gkm", *e.Depth)
	}
	maxInt := e.MaxIntensity
	if maxInt == "" {
		maxInt = "-"
	}
	return map[string]any{
		"title": fmt.Sprintf("📡 긴급지진속보 (제%d보 · %s)", e.Serial, tag),
		"color": color,
		"fields": []map[string]any{
			{"name": "진원지", "value": fmt.Sprintf("**%s**", e.Hypocenter), "inline": false},
			{"name": "규모", "value": magStr, "inline": true},
			{"name": "깊이", "value": depthStr, "inline": true},
			{"name": "최대진도", "value": maxInt, "inline": true},
		},
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}
}

func (n *Notifier) SendDetectStart(ctx context.Context, in DetectInput, pngBuf []byte) *DetectMessage {
	if n.webhookURL == "" {
		return nil
	}
	v := ValidateDetect(in)
	if v == nil {
		return nil
	}
	n.mu.Lock()
	now := time.Now()
	if now.Before(n.detectCooldownEnd) {
		n.mu.Unlock()
		return nil
	}
	n.detectCooldownEnd = now.Add(detectCooldown)
	n.mu.Unlock()

	body, ct, err := detectPayload(BuildDetectEmbed(v), pngBuf)
	if err != nil {
		return nil
	}
	sent, ok := requestDiscord(ctx, n.webhookURL, http.MethodPost, body, ct, true)
	if !ok || !digitsRe.MatchString(sent.ID) {
		return nil
	}
	msg := &DetectMessage{ID: sent.ID, Nonce: newNonce()}
	n.mu.Lock()
	n.lastDetect = msg
	n.mu.Unlock()
	return msg
}

func (n *Notifier) SendDetectFinal(ctx context.Context, in DetectInput, pngBuf []byte, msg *DetectMessage) bool {
	if n.webhookURL == "" || msg == nil {
		return false
	}
	v := ValidateDetect(in)
	if v == nil {
		return false
	}
	n.mu.Lock()
	m := n.lastDetect
	n.mu.Unlock()
	if m == nil || msg.ID != m.ID || msg.Nonce != m.Nonce {
		return false
	}
	body, ct, err := detectPayload(BuildDetectEmbed(v), pngBuf)
	if err != nil {
		return false
	}
	_, ok := requestDiscord(ctx, n.webhookURL+"/messages/"+m.ID, http.MethodPatch, body, ct, false)
	return ok
}

// SendEewReport sends a new EEW alert or PATCHes an existing one if originTime+nonce match.
// Returns the nonce for subsequent updates, or "" if skipped/failed.
func (n *Notifier) SendEewReport(ctx context.Context, in EewInput) (nonce string, ok bool) {
	if n.webhookURL == "" {
		return "", false
	}
	v := ValidateEew(in)
	if v == nil {
		return "", false
	}
	embed := BuildEewEmbed(v)
	body, err := json.Marshal(map[string]any{"embeds": []any{embed}})
	if err != nil {
		return "", false
	}

	key := v.EventID
	if key == "" {
		key = v.OriginTime
	}

	n.mu.Lock()
	if n.eewByEvent == nil {
		n.eewByEvent = make(map[string]*eewMessage)
	}
	last := n.eewByEvent[key]
	n.mu.Unlock()

	if last != nil && last.OriginTime == v.OriginTime && in.Nonce != "" && in.Nonce == last.Nonce {
		_, patched := requestDiscord(ctx, n.webhookURL+"/messages/"+last.ID, http.MethodPatch, body, "application/json", false)
		if !patched {
			n.mu.Lock()
			if n.eewByEvent[key] == last {
				delete(n.eewByEvent, key)
			}
			n.mu.Unlock()
			return "", false
		}
		return last.Nonce, true
	}

	n.mu.Lock()
	now := time.Now()
	if last != nil && now.Before(last.CooldownEnd) {
		n.mu.Unlock()
		return "", false
	}
	if last == nil {
		last = &eewMessage{}
		n.eewByEvent[key] = last
	}
	last.CooldownEnd = now.Add(eewCooldown)
	n.mu.Unlock()

	sent, sentOK := requestDiscord(ctx, n.webhookURL, http.MethodPost, body, "application/json", true)
	if !sentOK {
		return "", false
	}
	if digitsRe.MatchString(sent.ID) {
		newN := newNonce()
		n.mu.Lock()
		n.eewByEvent[key] = &eewMessage{ID: sent.ID, OriginTime: v.OriginTime, Nonce: newN, CooldownEnd: last.CooldownEnd}
		n.mu.Unlock()
		return newN, true
	}
	return "", true
}
