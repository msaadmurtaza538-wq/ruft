package lossdet

import (
	"testing"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/rtt"
)

func flight(t0 time.Time, n int, gap time.Duration) []*Pkt {
	out := make([]*Pkt, n)
	for i := range out {
		out[i] = &Pkt{PN: uint64(i + 1), SentAt: t0.Add(time.Duration(i) * gap)}
	}
	return out
}

func est(rttv time.Duration) *rtt.Estimator {
	var e rtt.Estimator
	e.Update(rttv, 0)
	return &e
}

func TestPTThreshold(t *testing.T) {
	t0 := time.Now()
	out := flight(t0, 10, time.Millisecond)
	d := &PT{Threshold: 3}
	// Packets 4 and 5 acknowledged: 1–3 have two later acks and are not lost yet.
	out[3].Acked, out[4].Acked = true, true
	for _, p := range out[:3] {
		p.LaterAcked = 2
	}
	if lost, _ := d.DetectLost(out, 5, t0, est(50*time.Millisecond)); len(lost) != 0 {
		t.Fatalf("lost with two later acks: %v", pns(lost))
	}
	out[5].Acked = true // packet 6 acknowledged too: now three later acks
	for _, p := range out[:3] {
		p.LaterAcked = 3
	}
	lost, _ := d.DetectLost(out, 6, t0, est(50*time.Millisecond))
	if len(lost) != 3 || lost[0].PN != 1 || lost[2].PN != 3 {
		t.Fatalf("lost %v", pns(lost))
	}
}

func TestQRWWaitsForWindow(t *testing.T) {
	t0 := time.Now()
	r := est(50 * time.Millisecond)
	out := flight(t0, 10, time.Millisecond)
	for _, p := range out[:9] {
		p.LaterAcked = 1 // packet 10 was acknowledged
	}
	out[9].Acked = true
	d := NewQRW()
	// Before 8 samples the window is min_RTT/4 = 12.5 ms, so the threshold is
	// latest (50 ms) + 12.5 ms = 62.5 ms after the send time.
	if lost, next := d.DetectLost(out, 10, t0.Add(60*time.Millisecond), r); len(lost) != 0 || next.IsZero() {
		t.Fatalf("declared too early: %v", pns(lost))
	}
	lost, _ := d.DetectLost(out, 10, t0.Add(64*time.Millisecond), r)
	if len(lost) != 2 || lost[0].PN != 1 { // packets 1 (sent t0) and 2 (t0+1ms) are past 62.5 ms
		t.Fatalf("lost %v", pns(lost))
	}
}

func TestQRWLearnsQuantile(t *testing.T) {
	r := est(50 * time.Millisecond)
	d := NewQRW()
	now := time.Now()
	// 100 samples of 1..100 ms: q95 = 95 ms, ×1.1 = 104.5 ms, clamped to SRTT (50 ms).
	for i := 1; i <= 100; i++ {
		d.OnAcked(&Pkt{OvertakenAt: now}, now.Add(time.Duration(i)*time.Millisecond), r)
	}
	if w := d.Window(now.Add(100*time.Millisecond), r); w != 50*time.Millisecond {
		t.Fatalf("window %v, want SRTT clamp 50ms", w)
	}
	// Small delays: all 2 ms → window = max(2.2 ms, min_RTT/8 = 6.25 ms).
	d = NewQRW()
	for i := 0; i < 20; i++ {
		d.OnAcked(&Pkt{OvertakenAt: now}, now.Add(2*time.Millisecond), r)
	}
	if w := d.Window(now, r); w != 6250*time.Microsecond {
		t.Fatalf("window %v, want floor 6.25ms", w)
	}
}

func TestQRWSpuriousFeedback(t *testing.T) {
	r := est(50 * time.Millisecond)
	d := NewQRW()
	now := time.Now()
	for i := 0; i < 10; i++ {
		d.OnAcked(&Pkt{OvertakenAt: now}, now.Add(10*time.Millisecond), r)
	}
	before := d.Window(now, r)
	// A packet declared lost is acked 30 ms after being overtaken: sample = 37.5 ms.
	for i := 0; i < 10; i++ {
		d.OnAcked(&Pkt{OvertakenAt: now, Lost: true}, now.Add(30*time.Millisecond), r)
	}
	after := d.Window(now, r)
	if !(after > before) || d.Spurious != 10 {
		t.Fatalf("window did not grow: %v -> %v", before, after)
	}
	if after != time.Duration(1.1*float64(37500*time.Microsecond)) {
		t.Fatalf("window %v, want 41.25ms", after)
	}
}

func TestQRWDecay(t *testing.T) {
	r := est(50 * time.Millisecond)
	d := NewQRW()
	now := time.Now()
	for i := 0; i < 10; i++ {
		d.OnAcked(&Pkt{OvertakenAt: now}, now.Add(40*time.Millisecond), r)
	}
	w0 := d.Window(now, r)
	w1 := d.Window(now.Add(40*time.Millisecond+40*50*time.Millisecond), r) // 40 RTTs quiet → 8 decay steps
	if !(w1 < w0) || w1 < 6250*time.Microsecond {
		t.Fatalf("decay: %v -> %v", w0, w1)
	}
}

func pns(ps []*Pkt) []uint64 {
	var r []uint64
	for _, p := range ps {
		r = append(r, p.PN)
	}
	return r
}
