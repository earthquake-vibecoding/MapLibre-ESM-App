package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func fptr(v float64) *float64 { return &v }

func TestValidateDetect(t *testing.T) {
	if ValidateDetect(DetectInput{}) != nil {
		t.Fatal("expected nil for empty input")
	}
	v := ValidateDetect(DetectInput{
		MaxJindo:   fptr(3.4),
		Count:      fptr(12.9),
		Start:      fptr(1700000000000),
		End:        fptr(1700000010000),
		Center:     []float64{139.7, 35.6},
		ScaleLabel: "3",
		Color:      "#ff0000",
		Top:        &DetectTop{Name: "Tokyo", Region: "Kanto", Jindo: fptr(3.4)},
	})
	if v == nil {
		t.Fatal("expected valid report")
	}
	if v.Count != 12 || v.Color != 0xff0000 || v.Top == nil || v.Top.Name != "Tokyo" {
		t.Fatalf("unexpected report: %+v", v)
	}
}

func TestSendEewReportPostAndPatch(t *testing.T) {
	var postCount, patchCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			postCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "123456789"})
		case r.Method == http.MethodPatch && r.URL.Path == "/messages/123456789":
			patchCount.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	n := NewNotifierWithURL(srv.URL)
	nonce, ok := n.SendEewReport(context.Background(), EewInput{
		Serial:     fptr(1),
		OriginTime: "2026-01-01 00:00:00",
		Hypocenter: "Tokyo Bay",
		Mag:        fptr(5.2),
		Depth:      fptr(40),
	})
	if !ok || nonce == "" {
		t.Fatalf("expected ok and nonce, got ok=%v nonce=%q", ok, nonce)
	}

	// Second report with same originTime + nonce should PATCH even within cooldown.
	nonce2, ok2 := n.SendEewReport(context.Background(), EewInput{
		Serial:     fptr(2),
		OriginTime: "2026-01-01 00:00:00",
		Hypocenter: "Tokyo Bay",
		Nonce:      nonce,
		IsFinal:    true,
	})
	if !ok2 || nonce2 != nonce {
		t.Fatalf("expected patch ok, got ok=%v nonce=%q", ok2, nonce2)
	}
	if postCount.Load() != 1 || patchCount.Load() != 1 {
		t.Fatalf("expected 1 POST and 1 PATCH, got %d POST, %d PATCH", postCount.Load(), patchCount.Load())
	}
}
