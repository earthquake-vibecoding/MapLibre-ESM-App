package detect

import (
	"fmt"
	"testing"
)

func makeTestPoints(n int) []Point {
	pts := make([]Point, n)
	for i := 0; i < n; i++ {
		pts[i] = Point{
			Code:   fmt.Sprintf("STN%04d", i),
			Name:   fmt.Sprintf("Station%d", i),
			Region: "TestRegion",
			Location: &Location{
				Latitude:  35.0 + float64(i)*0.01,
				Longitude: 139.0 + float64(i)*0.01,
			},
			Point: &Pixel{X: i % 352, Y: i / 352},
		}
	}
	return pts
}

func TestClusterDetectionAndExpiry(t *testing.T) {
	pts := makeTestPoints(4)
	r := NewRunner(pts)

	w, h := 352, 400
	rgba := make([]byte, w*h*4)

	// Frame 1: baseline (-3.0 jindo: r=0,g=0,b=205,a=255)
	for i := 0; i < 4; i++ {
		off := (pts[i].Point.Y*w + pts[i].Point.X) * 4
		rgba[off], rgba[off+1], rgba[off+2], rgba[off+3] = 0, 0, 205, 255
	}
	res1 := r.ProcessRGBA("20261210120001", rgba, w, h, 1000)
	if res1.ActiveCount != 0 {
		t.Fatalf("expected 0 active on baseline, got %d", res1.ActiveCount)
	}

	// Frame 2 & 3: spike to ~2.0 jindo (r=255,g=255,b=0,a=255) so median filter passes 2.0
	for i := 0; i < 4; i++ {
		off := (pts[i].Point.Y*w + pts[i].Point.X) * 4
		rgba[off], rgba[off+1], rgba[off+2], rgba[off+3] = 255, 255, 0, 255
	}
	res2 := r.ProcessRGBA("20261210120002", rgba, w, h, 2000)
	res3 := r.ProcessRGBA("20261210120003", rgba, w, h, 3000)
	if res3.ActiveCount != 4 || (!res2.Started && !res3.Started) {
		t.Fatalf("expected 4 active and Started=true, got active=%d started2=%v started3=%v", res3.ActiveCount, res2.Started, res3.Started)
	}

	// Duplicate/older timestamp must be skipped
	resDup := r.ProcessRGBA("20261210120003", rgba, w, h, 3500)
	if !resDup.Skipped {
		t.Fatalf("expected duplicate timestamp to be skipped")
	}

	// Expire after ExpireMs (10000ms) with transparent pixels
	for i := range rgba {
		rgba[i] = 0
	}
	resEnd := r.ProcessRGBA("20261210120014", rgba, w, h, 14000)
	if !resEnd.Ended || resEnd.ActiveCount != 0 {
		t.Fatalf("expected Ended=true and ActiveCount=0, got ended=%v active=%d", resEnd.Ended, resEnd.ActiveCount)
	}
	if resEnd.EndedEpisode.Count != 4 {
		t.Fatalf("expected EndedEpisode.Count=4, got %d", resEnd.EndedEpisode.Count)
	}
}

func BenchmarkProcessRGBA(b *testing.B) {
	pts := makeTestPoints(700)
	r := NewRunner(pts)
	w, h := 352, 400
	rgba := make([]byte, w*h*4)
	for i := 0; i < len(pts); i++ {
		off := (pts[i].Point.Y*w + pts[i].Point.X) * 4
		rgba[off], rgba[off+1], rgba[off+2], rgba[off+3] = 0, 0, 205, 255
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.ProcessRGBA("", rgba, w, h, int64(i)*1000)
	}
}

func BenchmarkEncodeFrameJSON(b *testing.B) {
	pts := makeTestPoints(700)
	r := NewRunner(pts)
	w, h := 352, 400
	rgba := make([]byte, w*h*4)
	r.ProcessRGBA("20261210120001", rgba, w, h, 1000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.EncodeFrameJSON("20261210120001", 2000)
	}
}
