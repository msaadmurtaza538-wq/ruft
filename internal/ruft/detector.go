package ruft

import (
	"sort"
	"time"
)

type DetectorKind string

const (
	DetectorPT  DetectorKind = "pt"
	DetectorQRW DetectorKind = "qrw"
)

func ParseDetector(s string) (DetectorKind, bool) {
	switch s {
	case "pt", "PT":
		return DetectorPT, true
	case "qrw", "QRW", "c1", "C1":
		return DetectorQRW, true
	default:
		return "", false
	}
}

type LossDetector struct {
	Kind    DetectorKind
	samples []time.Duration // ring/window of last 128 reordering delays
}

func NewLossDetector(kind DetectorKind) *LossDetector {
	return &LossDetector{
		Kind:    kind,
		samples: make([]time.Duration, 0, 128),
	}
}

func (d *LossDetector) AddSample(delay time.Duration, wasWronglyDeclaredLost bool) {
	if delay < 0 {
		delay = 0
	}
	if wasWronglyDeclaredLost {
		// 25% larger delay feedback on wrongly declared loss (Stage 2 Report §5).
		delay = time.Duration(float64(delay) * 1.25)
	}
	if len(d.samples) >= 128 {
		copy(d.samples, d.samples[1:])
		d.samples[len(d.samples)-1] = delay
	} else {
		d.samples = append(d.samples, delay)
	}
}

func (d *LossDetector) ReorderingWindow(minRTT, srtt time.Duration) time.Duration {
	if len(d.samples) < 8 {
		return minRTT / 4
	}
	p95 := quantile95(d.samples)
	wnd := time.Duration(float64(p95) * 1.1)
	floor := minRTT / 8
	if wnd < floor {
		wnd = floor
	}
	if srtt > 0 && wnd > srtt {
		wnd = srtt
	}
	return wnd
}

func (d *LossDetector) ShouldDeclareLost(now, sentAt time.Time, laterAcked int, latestRTT, reoWnd time.Duration) bool {
	if laterAcked == 0 {
		return false
	}
	if d.Kind == DetectorPT {
		return laterAcked >= 3
	}
	return now.Sub(sentAt) > latestRTT+reoWnd
}

func quantile95(vals []time.Duration) time.Duration {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(vals))
	copy(cp, vals)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(0.95 * float64(len(cp)-1))
	return cp[idx]
}
