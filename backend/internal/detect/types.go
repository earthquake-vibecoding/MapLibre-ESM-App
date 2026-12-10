package detect

const (
	DeltaWindow        = 10
	MedianWindow       = 3
	RiseThreshold      = 1.2
	NeighborRise       = 0.8
	NeighborMinCount   = 2
	NeighborMinRatio   = 0.6
	FeltJindo          = -0.5
	SustainJindo       = -0.5
	AnomalyJindo       = 3.0
	AnomalyJindoIsland = 4.5
	IslandStrongJindo  = 4.2
	ExpireMs           = 10000
	WebhookMinJindo    = 0.5

	NeighborNearKm = 20.0
	NeighborFarKm  = 30.0
	NeighborMin    = 3
)

// Point represents a station entry from intensity-points-v1.json.
type Point struct {
	Code        string    `json:"Code"`
	Name        string    `json:"Name"`
	Region      string    `json:"Region"`
	IsSuspended bool      `json:"IsSuspended"`
	Location    *Location `json:"Location"`
	Point       *Pixel    `json:"Point"`
}

type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type Pixel struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Station holds per-station detection state without pointers or heap-allocated slices.
type Station struct {
	CodeIdx int32
	PX      int32
	PY      int32
	Lon     float64
	Lat     float64

	HasJindo bool
	Jindo    float64

	RawHist [MedianWindow]float64
	RawLen  uint8
	RawHead uint8

	Delta    [DeltaWindow]float64
	DeltaLen uint8
	DeltaIdx uint8
	DeltaSum float64

	NearOff uint32
	NearLen uint16

	EventIdx   int32 // -1 when no active event
	ExpireTime int64

	ColorRGB int32 // 0xRRGGBB, -1 when transparent
}

// Event represents an active seismic detection cluster.
type Event struct {
	Active    bool
	ID        uint64
	StartTime int64
	MaxLevel  uint8
	MaxJindo  float64
}

// Episode summarizes a live or completed detection episode.
type Episode struct {
	Start    int64
	End      int64
	Count    int
	Center   [2]float64
	MaxJindo float64
	TopIdx   int32
}

// FrameResult is returned by Runner.ProcessRGBA / ProcessGIF on each 1Hz tick.
type FrameResult struct {
	Skipped         bool
	Updated         bool
	DetectedUpdated bool
	ActiveCount     int
	Started         bool
	Ended           bool
	EndedEpisode    Episode
	SoundJindo      float64
	NewEventCenter  [2]float64
	HasNewCenter    bool
}
