package detect

import (
	"bytes"
	"encoding/json"
	"image/gif"
	"math"
	"os"
	"sort"
	"strconv"
	"sync"
)

// StationMeta holds immutable station metadata separate from the hot-path Station struct.
type StationMeta struct {
	Code   string
	Name   string
	Region string
}

type episodeAcc struct {
	start    int64
	maxJindo float64
	sumLon   float64
	sumLat   float64
	count    int
	topIdx   int32
	topJindo float64
}

// Runner executes 1Hz seismic detection over fixed, pointer-free station buffers.
type Runner struct {
	mu       sync.Mutex
	stations []Station
	meta     []StationMeta
	nearIdx  []int32
	events   []Event
	nextEvID uint64

	jindoOut []int16
	colorOut []int32
	rgbaBuf  []byte
	jsonBuf  []byte

	lastFrameTime string
	wasDetecting  bool
	pendingStart  bool
	episode       episodeAcc
}

// NewRunnerFromFile loads stations from intensity-points-v1.json and initializes a Runner.
func NewRunnerFromFile(path string) (*Runner, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return NewRunnerFromBytes(data)
}

// NewRunnerFromBytes loads stations from JSON bytes and initializes a Runner.
func NewRunnerFromBytes(data []byte) (*Runner, error) {
	var points []Point
	if err := json.Unmarshal(data, &points); err != nil {
		return nil, err
	}
	return NewRunner(points), nil
}

// NewRunner initializes a Runner with precomputed neighbor indices and fixed buffers.
func NewRunner(points []Point) *Runner {
	stations := make([]Station, 0, len(points))
	meta := make([]StationMeta, 0, len(points))

	for _, p := range points {
		if p.Location == nil || p.IsSuspended || p.Point == nil {
			continue
		}
		idx := int32(len(stations))
		stations = append(stations, Station{
			CodeIdx:  idx,
			PX:       int32(p.Point.X),
			PY:       int32(p.Point.Y),
			Lon:      p.Location.Longitude,
			Lat:      p.Location.Latitude,
			EventIdx: -1,
			ColorRGB: -1,
		})
		meta = append(meta, StationMeta{
			Code:   p.Code,
			Name:   p.Name,
			Region: p.Region,
		})
	}

	nearIdx := computeNeighbors(stations)
	n := len(stations)

	r := &Runner{
		stations: stations,
		meta:     meta,
		nearIdx:  nearIdx,
		events:   make([]Event, n),
		nextEvID: 1,
		jindoOut: make([]int16, n),
		colorOut: make([]int32, n),
		jsonBuf:  make([]byte, 0, n*12+1024),
	}
	r.resetEpisode()
	return r
}

func (r *Runner) resetEpisode() {
	r.episode = episodeAcc{
		start:    math.MaxInt64,
		maxJindo: -99,
		topIdx:   -1,
		topJindo: -99,
	}
}

// StationCount returns the number of active stations.
func (r *Runner) StationCount() int {
	return len(r.stations)
}

// StationMetaAt returns metadata for station index i.
func (r *Runner) StationMetaAt(i int) StationMeta {
	return r.meta[i]
}

// ProcessGIF decodes a kmoni GIF frame into a reusable RGBA buffer and runs detection.
func (r *Runner) ProcessGIF(timeStr string, gifBytes []byte, nowMs int64) (FrameResult, error) {
	img, err := gif.Decode(bytes.NewReader(gifBytes))
	if err != nil {
		return FrameResult{}, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	need := w * h * 4

	r.mu.Lock()
	if cap(r.rgbaBuf) < need {
		r.rgbaBuf = make([]byte, need)
	} else {
		r.rgbaBuf = r.rgbaBuf[:need]
	}
	off := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			r.rgbaBuf[off] = uint8(cr >> 8)
			r.rgbaBuf[off+1] = uint8(cg >> 8)
			r.rgbaBuf[off+2] = uint8(cb >> 8)
			r.rgbaBuf[off+3] = uint8(ca >> 8)
			off += 4
		}
	}
	res := r.processRGBALocked(timeStr, r.rgbaBuf, w, h, nowMs)
	r.mu.Unlock()
	return res, nil
}

// ProcessRGBA runs 1Hz detection on an RGBA image buffer with zero heap allocations.
func (r *Runner) ProcessRGBA(timeStr string, rgba []byte, width, height int, nowMs int64) FrameResult {
	r.mu.Lock()
	res := r.processRGBALocked(timeStr, rgba, width, height, nowMs)
	r.mu.Unlock()
	return res
}

func (r *Runner) processRGBALocked(timeStr string, rgba []byte, width, height int, nowMs int64) FrameResult {
	if timeStr != "" && r.lastFrameTime != "" && timeStr <= r.lastFrameTime {
		return FrameResult{Skipped: true}
	}
	if timeStr != "" {
		r.lastFrameTime = timeStr
	}

	expiredAny := r.expireStationsLocked(nowMs)
	var res FrameResult
	res.SoundJindo = -3.0

	// Phase 1: sample pixels, median filter, delta ring buffer.
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		px, py := int(stn.PX), int(stn.PY)
		if px < 0 || px >= width || py < 0 || py >= height {
			continue
		}
		idx := (py*width + px) * 4
		if idx+3 >= len(rgba) {
			continue
		}
		cr, cg, cb, ca := rgba[idx], rgba[idx+1], rgba[idx+2], rgba[idx+3]

		newColor := int32(-1)
		hasJindo := false
		rawJindo := 0.0
		if ca > 0 {
			newColor = (int32(cr) << 16) | (int32(cg) << 8) | int32(cb)
			rawJindo = RGBToJindo(cr, cg, cb)
			hasJindo = true
		}

		if stn.ColorRGB != newColor {
			stn.ColorRGB = newColor
			res.Updated = true
		}

		if hasJindo {
			filtered := applyMedianFilter(stn, rawJindo)
			delta := 0.0
			if stn.HasJindo {
				delta = filtered - stn.Jindo
			}
			stn.HasJindo = true
			stn.Jindo = filtered
			pushDelta(stn, delta)
		} else {
			stn.HasJindo = false
			stn.Jindo = 0
			stn.RawLen = 0
			stn.RawHead = 0
			stn.DeltaLen = 0
			stn.DeltaIdx = 0
			stn.DeltaSum = 0
		}
	}

	// Phase 2: cluster detection & event state transitions.
	var newEventID uint64
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		isIsland := stn.NearLen == 0
		thresh := AnomalyJindo
		if isIsland {
			thresh = AnomalyJindoIsland
		}
		if stn.EventIdx < 0 && stn.DeltaSum < NeighborRise && stn.HasJindo && stn.Jindo >= thresh {
			continue
		}

		if stn.DeltaSum > RiseThreshold {
			targetIdx := stn.EventIdx
			if targetIdx < 0 {
				nearEnd := int(stn.NearOff) + int(stn.NearLen)
				for k := int(stn.NearOff); k < nearEnd; k++ {
					nb := &r.stations[r.nearIdx[k]]
					if nb.EventIdx >= 0 {
						targetIdx = nb.EventIdx
						break
					}
				}
				if targetIdx < 0 {
					rCount := 0
					for k := int(stn.NearOff); k < nearEnd; k++ {
						if r.stations[r.nearIdx[k]].DeltaSum > NeighborRise {
							rCount++
						}
					}
					isIslandAndStrong := isIsland && stn.HasJindo && stn.Jindo >= IslandStrongJindo
					nLen := int(stn.NearLen)
					ratio := 0.0
					if nLen > 0 {
						ratio = float64(rCount) / float64(nLen)
					}
					hasEnough := nLen > 0 && (rCount >= NeighborMinCount || rCount == nLen) && ratio >= NeighborMinRatio
					isFelt := stn.HasJindo && stn.Jindo >= FeltJindo
					if isFelt && (isIslandAndStrong || hasEnough) {
						evIdx := r.allocEventLocked(nowMs, stn.Jindo)
						if evIdx >= 0 {
							targetIdx = evIdx
							if newEventID == 0 {
								newEventID = r.events[evIdx].ID
							}
						}
					}
				}
			} else {
				targetStart := r.events[targetIdx].StartTime
				nearEnd := int(stn.NearOff) + int(stn.NearLen)
				for k := int(stn.NearOff); k < nearEnd; k++ {
					nb := &r.stations[r.nearIdx[k]]
					if nb.EventIdx >= 0 && r.events[nb.EventIdx].ID != r.events[targetIdx].ID {
						if r.events[nb.EventIdx].StartTime < targetStart {
							targetIdx = nb.EventIdx
							targetStart = r.events[targetIdx].StartTime
						}
					}
				}
			}

			if targetIdx >= 0 {
				stn.EventIdx = targetIdx
				res.SoundJindo = updateEventMax(&r.events[targetIdx], stn.HasJindo, stn.Jindo, res.SoundJindo)
				stn.ExpireTime = nowMs + ExpireMs
				res.DetectedUpdated = true
			}
		} else if stn.EventIdx >= 0 && stn.HasJindo && stn.Jindo >= SustainJindo {
			res.SoundJindo = updateEventMax(&r.events[stn.EventIdx], stn.HasJindo, stn.Jindo, res.SoundJindo)
			stn.ExpireTime = nowMs + ExpireMs
			res.DetectedUpdated = true
		}
	}

	if newEventID != 0 {
		var sumLon, sumLat float64
		var cnt int
		for i := 0; i < len(r.stations); i++ {
			stn := &r.stations[i]
			if stn.EventIdx >= 0 && r.events[stn.EventIdx].ID == newEventID {
				sumLon += stn.Lon
				sumLat += stn.Lat
				cnt++
			}
		}
		if cnt > 0 {
			res.NewEventCenter = [2]float64{sumLon / float64(cnt), sumLat / float64(cnt)}
			res.HasNewCenter = true
		}
	}

	// Phase 3: output arrays & episode edge tracking.
	activeCount := 0
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		if stn.HasJindo {
			r.jindoOut[i] = int16(math.Round(stn.Jindo * 10))
		} else {
			r.jindoOut[i] = -30
		}
		r.colorOut[i] = stn.ColorRGB
		if stn.EventIdx >= 0 {
			activeCount++
		}
	}
	res.ActiveCount = activeCount

	if activeCount > 0 && !r.wasDetecting {
		r.pendingStart = true
	}
	r.wasDetecting = activeCount > 0
	if r.pendingStart && activeCount > 0 {
		if ep, ok := r.collectLiveLocked(nowMs); ok && ep.MaxJindo >= WebhookMinJindo {
			r.pendingStart = false
			res.Started = true
		}
	}

	if expiredAny && activeCount == 0 {
		if ep, ok := r.finishEpisodeLocked(nowMs); ok {
			res.Ended = true
			res.EndedEpisode = ep
		}
		r.clearEventsLocked()
	}

	return res
}

func (r *Runner) expireStationsLocked(nowMs int64) bool {
	expiredAny := false
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		if stn.EventIdx >= 0 && nowMs > stn.ExpireTime {
			ev := &r.events[stn.EventIdx]
			r.episode.count++
			if ev.StartTime < r.episode.start {
				r.episode.start = ev.StartTime
			}
			evMax := ev.MaxJindo
			if evMax > r.episode.maxJindo {
				r.episode.maxJindo = evMax
			}
			if r.meta[i].Name != "" && (r.episode.topIdx < 0 || evMax > r.episode.topJindo) {
				r.episode.topIdx = int32(i)
				r.episode.topJindo = evMax
			}
			r.episode.sumLon += stn.Lon
			r.episode.sumLat += stn.Lat

			stn.EventIdx = -1
			stn.ExpireTime = 0
			expiredAny = true
		}
	}
	return expiredAny
}

func (r *Runner) finishEpisodeLocked(nowMs int64) (Episode, bool) {
	if r.episode.count == 0 || r.episode.maxJindo <= -99 {
		r.resetEpisode()
		return Episode{}, false
	}
	start := r.episode.start
	if start == math.MaxInt64 {
		start = nowMs
	}
	ep := Episode{
		Start:    start,
		End:      nowMs,
		Count:    r.episode.count,
		Center:   [2]float64{r.episode.sumLon / float64(r.episode.count), r.episode.sumLat / float64(r.episode.count)},
		MaxJindo: r.episode.maxJindo,
		TopIdx:   r.episode.topIdx,
	}
	r.resetEpisode()
	return ep, true
}

func (r *Runner) collectLiveLocked(nowMs int64) (Episode, bool) {
	var ep Episode
	ep.Start = math.MaxInt64
	ep.MaxJindo = -99
	ep.TopIdx = -1
	var sumLon, sumLat float64
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		if stn.EventIdx < 0 {
			continue
		}
		ep.Count++
		ev := &r.events[stn.EventIdx]
		evMax := ev.MaxJindo
		if evMax > ep.MaxJindo {
			ep.MaxJindo = evMax
			if r.meta[i].Name != "" {
				ep.TopIdx = int32(i)
			}
		}
		if ev.StartTime < ep.Start {
			ep.Start = ev.StartTime
		}
		sumLon += stn.Lon
		sumLat += stn.Lat
	}
	if ep.Count == 0 {
		return Episode{}, false
	}
	if ep.Start == math.MaxInt64 {
		ep.Start = nowMs
	}
	ep.Center = [2]float64{sumLon / float64(ep.Count), sumLat / float64(ep.Count)}
	return ep, true
}

// CollectLiveEpisode returns the current active episode summary.
func (r *Runner) CollectLiveEpisode(nowMs int64) (Episode, bool) {
	r.mu.Lock()
	ep, ok := r.collectLiveLocked(nowMs)
	r.mu.Unlock()
	return ep, ok
}

func (r *Runner) allocEventLocked(startTime int64, jindo float64) int32 {
	for i := 0; i < len(r.events); i++ {
		if !r.events[i].Active {
			id := r.nextEvID
			r.nextEvID++
			r.events[i] = Event{
				Active:    true,
				ID:        id,
				StartTime: startTime,
				MaxLevel:  0,
				MaxJindo:  jindo,
			}
			return int32(i)
		}
	}
	return -1
}

func (r *Runner) clearEventsLocked() {
	for i := 0; i < len(r.events); i++ {
		r.events[i].Active = false
	}
}

// EncodeFrameJSON encodes the SSE frame payload into an internal reusable buffer (0 allocs).
func (r *Runner) EncodeFrameJSON(timeStr string, delayMs int64) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()

	b := r.jsonBuf[:0]
	b = append(b, `{"time":"`...)
	b = append(b, timeStr...)
	b = append(b, `","delayMs":`...)
	b = strconv.AppendInt(b, delayMs, 10)

	b = append(b, `,"j":[`...)
	for i, v := range r.jindoOut {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, int64(v), 10)
	}

	b = append(b, `],"c":[`...)
	for i, v := range r.colorOut {
		if i > 0 {
			b = append(b, ',')
		}
		b = strconv.AppendInt(b, int64(v), 10)
	}

	b = append(b, `],"ev":[`...)
	firstEv := true
	for i := 0; i < len(r.stations); i++ {
		stn := &r.stations[i]
		if stn.EventIdx < 0 {
			continue
		}
		if !firstEv {
			b = append(b, ',')
		}
		firstEv = false
		ev := &r.events[stn.EventIdx]
		b = append(b, `{"c":"`...)
		b = append(b, r.meta[i].Code...)
		b = append(b, `","m":`...)
		b = strconv.AppendInt(b, int64(math.Round(ev.MaxJindo*10)), 10)
		b = append(b, `,"s":`...)
		b = strconv.AppendInt(b, ev.StartTime, 10)
		b = append(b, '}')
	}
	b = append(b, `]}`...)
	r.jsonBuf = b
	return b
}

func applyMedianFilter(stn *Station, raw float64) float64 {
	stn.RawHist[stn.RawHead] = raw
	stn.RawHead = (stn.RawHead + 1) % MedianWindow
	if stn.RawLen < MedianWindow {
		stn.RawLen++
	}
	switch stn.RawLen {
	case 1:
		return stn.RawHist[0]
	case 2:
		if stn.RawHist[0] < stn.RawHist[1] {
			return stn.RawHist[1]
		}
		return stn.RawHist[0]
	default:
		a, b, c := stn.RawHist[0], stn.RawHist[1], stn.RawHist[2]
		if a > b {
			a, b = b, a
		}
		if b > c {
			b = c
		}
		if a > b {
			b = a
		}
		return b
	}
}

func pushDelta(stn *Station, d float64) {
	if stn.DeltaLen == DeltaWindow {
		stn.DeltaSum -= stn.Delta[stn.DeltaIdx]
	} else {
		stn.DeltaLen++
	}
	stn.Delta[stn.DeltaIdx] = d
	stn.DeltaSum += d
	stn.DeltaIdx = (stn.DeltaIdx + 1) % DeltaWindow
}

func getLevel(jindo float64) uint8 {
	if jindo < -1 {
		return 1
	}
	if jindo < 1 {
		return 2
	}
	if jindo < 3 {
		return 3
	}
	if jindo < 4.5 {
		return 4
	}
	return 5
}

func updateEventMax(ev *Event, hasJindo bool, jindo, prevSound float64) float64 {
	if !hasJindo {
		return prevSound
	}
	if jindo > ev.MaxJindo {
		ev.MaxJindo = jindo
	}
	lvl := getLevel(jindo)
	if lvl > ev.MaxLevel {
		ev.MaxLevel = lvl
		if jindo > prevSound {
			return jindo
		}
	}
	return prevSound
}

func haversineKm(lon1, lat1, lon2, lat2 float64) float64 {
	const deg2rad = math.Pi / 180.0
	dLat := (lat2 - lat1) * deg2rad
	dLon := (lon2 - lon1) * deg2rad
	sLat := math.Sin(dLat / 2)
	sLon := math.Sin(dLon / 2)
	h := sLat*sLat + math.Cos(lat1*deg2rad)*math.Cos(lat2*deg2rad)*sLon*sLon
	return 6371.0 * 2.0 * math.Atan2(math.Sqrt(h), math.Sqrt(1.0-h))
}

type neighborDist struct {
	idx  int32
	dist float64
}

func computeNeighbors(stations []Station) []int32 {
	var nearIdx []int32
	var buf []neighborDist
	for i := 0; i < len(stations); i++ {
		buf = buf[:0]
		for j := 0; j < len(stations); j++ {
			if i == j {
				continue
			}
			d := haversineKm(stations[i].Lon, stations[i].Lat, stations[j].Lon, stations[j].Lat)
			if d <= NeighborFarKm {
				buf = append(buf, neighborDist{idx: int32(j), dist: d})
			}
		}
		sort.Slice(buf, func(a, b int) bool { return buf[a].dist < buf[b].dist })
		off := uint32(len(nearIdx))
		cnt := uint16(0)
		for k, item := range buf {
			if item.dist <= NeighborNearKm || k < NeighborMin {
				nearIdx = append(nearIdx, item.idx)
				cnt++
			}
		}
		stations[i].NearOff = off
		stations[i].NearLen = cnt
	}
	return nearIdx
}
