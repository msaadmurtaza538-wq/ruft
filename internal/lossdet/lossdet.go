// Package lossdet holds RUFT's pluggable loss detectors (proposal §4, §5.1).
//
//   - PT  — packet threshold, the baseline: a packet is lost once three packets
//     sent after it have been acknowledged (proposal Table 3). This is the
//     DupThresh = 3 rule of TCP fast retransmit and SACK recovery (RFC 5681,
//     RFC 6675); QUIC's kPacketThreshold = 3 (RFC 9002 §6.1.1) is the same
//     idea measured in packet-number distance.
//   - QRW — C1, the quantile-tracking reordering window: a packet is lost once a
//     later-sent packet is acknowledged AND the packet is older than
//     latest_rtt + reo_wnd, where reo_wnd is learned from measured reordering
//     delays (RACK form, RFC 8985, with a different window).
//
// Both detectors see the same events, so every RUFT variant differs from
// RUFT-base in this one module only.
package lossdet

import (
	"fmt"
	"sort"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/rtt"
)

// Pkt is one transmission as tracked by the sender.
type Pkt struct {
	PN          uint64    // packet number (new for every transmission)
	Chunk       uint32    // data chunk it carries
	SentAt      time.Time // send time
	OvertakenAt time.Time // ACK time (corrected for ACK delay) when a later-sent packet was first acknowledged
	LaterAcked  int       // number of later-sent packets acknowledged so far
	Acked       bool
	Lost        bool // declared lost (by the detector or the RTO)
	Retx        bool // carries a chunk sent before
}

// Detector decides when an unacknowledged packet is lost.
type Detector interface {
	Name() string
	// OnAcked is called for each newly acknowledged packet, including packets
	// that were already declared lost (a spurious loss declaration).
	// tAck is the ACK's arrival time minus the reported ACK delay.
	OnAcked(p *Pkt, tAck time.Time, r *rtt.Estimator)
	// DetectLost returns the packets in flight that are now lost and the time
	// at which it should be called again (zero if no timer is needed).
	// out holds packets in packet-number order; entries that are acked or lost
	// must be skipped.
	DetectLost(out []*Pkt, largestAcked uint64, now time.Time, r *rtt.Estimator) (lost []*Pkt, next time.Time)
	// Window is the current reordering window (0 for PT), for logging.
	Window(now time.Time, r *rtt.Estimator) time.Duration
}

// New returns a detector by name: "pt" (baseline) or "qrw" (C1).
func New(name string) (Detector, error) {
	switch name {
	case "pt", "base", "baseline":
		return &PT{Threshold: 3}, nil
	case "qrw", "c1", "m1":
		return NewQRW(), nil
	}
	return nil, fmt.Errorf("unknown detector %q (use pt or qrw)", name)
}

// ---------------------------------------------------------------- PT (baseline)

// PT is the packet-threshold detector.
type PT struct{ Threshold int }

func (d *PT) Name() string                                   { return "pt" }
func (d *PT) OnAcked(*Pkt, time.Time, *rtt.Estimator)        {}
func (d *PT) Window(time.Time, *rtt.Estimator) time.Duration { return 0 }

func (d *PT) DetectLost(out []*Pkt, largest uint64, now time.Time, r *rtt.Estimator) ([]*Pkt, time.Time) {
	var lost []*Pkt
	for _, p := range out {
		if p.PN >= largest {
			break
		}
		if p.Acked || p.Lost {
			continue
		}
		if p.LaterAcked >= d.Threshold {
			lost = append(lost, p)
		}
	}
	return lost, time.Time{}
}

// ---------------------------------------------------------------- QRW (C1)

// QRW parameters (proposal §5.1). They were fixed before the Stage 3 runs.
const (
	QRWSamples     = 128  // reordering-delay samples kept
	QRWQuantile    = 0.95 // tracked quantile
	QRWMargin      = 1.1  // reo_wnd = margin × q95
	QRWMinSamples  = 8    // below this, reo_wnd = min_RTT/4
	QRWSpuriousInf = 1.25 // a spurious declaration feeds back a 25% larger sample
	QRWDecayAfter  = 32   // RTTs without a sample before decay starts
	QRWDecay       = 0.9  // per RTT, toward min_RTT/8
)

// QRW is C1, the quantile-tracking reordering window.
type QRW struct {
	ring       [QRWSamples]time.Duration
	n, next    int
	q          time.Duration // cached q95
	lastSample time.Time
	Samples    int // total samples taken (for logging)
	Spurious   int // spurious declarations fed back
}

// NewQRW returns a fresh C1 detector.
func NewQRW() *QRW { return &QRW{} }

func (d *QRW) Name() string { return "qrw" }

func (d *QRW) add(s time.Duration, now time.Time) {
	if s < 0 {
		s = 0
	}
	d.ring[d.next] = s
	d.next = (d.next + 1) % QRWSamples
	if d.n < QRWSamples {
		d.n++
	}
	d.Samples++
	d.lastSample = now
	tmp := make([]time.Duration, d.n)
	copy(tmp, d.ring[:d.n])
	sort.Slice(tmp, func(i, j int) bool { return tmp[i] < tmp[j] })
	// nearest-rank 95th percentile
	idx := int(QRWQuantile*float64(d.n)+0.999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= d.n {
		idx = d.n - 1
	}
	d.q = tmp[idx]
}

// OnAcked records a reordering-delay sample for every packet that was
// overtaken before being acknowledged. If the packet had been declared lost,
// the declaration was spurious and the sample is inflated by 25% so the
// window grows at once (proposal §5.1 step 5).
func (d *QRW) OnAcked(p *Pkt, tAck time.Time, r *rtt.Estimator) {
	if p.OvertakenAt.IsZero() {
		return
	}
	s := tAck.Sub(p.OvertakenAt)
	if p.Lost {
		s = time.Duration(float64(s) * QRWSpuriousInf)
		d.Spurious++
	}
	d.add(s, tAck)
}

// Window returns the current reordering window.
func (d *QRW) Window(now time.Time, r *rtt.Estimator) time.Duration {
	minRTT, srtt := r.MinRTT(), r.SRTT()
	if d.n < QRWMinSamples {
		return minRTT / 4
	}
	lo, hi := minRTT/8, srtt
	if hi < lo {
		hi = lo
	}
	w := time.Duration(QRWMargin * float64(d.q))
	if w < lo {
		w = lo
	}
	if w > hi {
		w = hi
	}
	// Decay 10% per RTT toward min_RTT/8 after 32 RTTs without a sample.
	if srtt > 0 {
		quiet := now.Sub(d.lastSample) - QRWDecayAfter*srtt
		if quiet > 0 {
			k := int(quiet / srtt)
			for i := 0; i < k && w > lo; i++ {
				w = time.Duration(float64(w) * QRWDecay)
			}
			if w < lo {
				w = lo
			}
		}
	}
	return w
}

func (d *QRW) DetectLost(out []*Pkt, largest uint64, now time.Time, r *rtt.Estimator) ([]*Pkt, time.Time) {
	// Proposal §5.1 step 4: lost when older than latest RTT + reo_wnd.
	thr := r.Latest() + d.Window(now, r)
	var lost []*Pkt
	var next time.Time
	for _, p := range out {
		if p.PN >= largest {
			break
		}
		if p.Acked || p.Lost || p.LaterAcked == 0 {
			continue
		}
		deadline := p.SentAt.Add(thr)
		if !now.Before(deadline) {
			lost = append(lost, p)
		} else if next.IsZero() || deadline.Before(next) {
			next = deadline
		}
	}
	return lost, next
}
