package kmoni

import "testing"

func TestRingBufferPutGet(t *testing.T) {
	rb := NewRingBuffer()
	rb.Put("20261211040000", []byte("rt1"), []byte("est1"))

	got, ok := rb.Get("20261211040000", false, nil)
	if !ok || string(got) != "rt1" {
		t.Fatalf("expected rt1, got %q (ok=%v)", got, ok)
	}
	got, ok = rb.Get("20261211040000", true, nil)
	if !ok || string(got) != "est1" {
		t.Fatalf("expected est1, got %q (ok=%v)", got, ok)
	}
}

func BenchmarkRingBufferPutGet(b *testing.B) {
	rb := NewRingBuffer()
	rt := make([]byte, 16*1024)
	est := make([]byte, 16*1024)
	dst := make([]byte, 0, 16*1024)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rb.Put("20261211040000", rt, est)
		dst, _ = rb.Get("20261211040000", false, dst)
	}
}
