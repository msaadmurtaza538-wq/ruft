package receiver

import (
	"sort"

	"github.com/msaadmurtaza538-wq/ruft/internal/wire"
)

// pnRanges tracks received packet numbers as sorted, merged, inclusive
// intervals (ascending). Only the most recent maxKept intervals are kept:
// older ones were reported in earlier ACKs, and the sender has either seen
// them or will recover through its timers.
type pnRanges struct {
	r       []wire.Range
	maxKept int
}

func newPNRanges() *pnRanges { return &pnRanges{maxKept: 256} }

// Add records pn and reports whether it was new.
func (s *pnRanges) Add(pn uint64) bool {
	// i = first interval with Hi >= pn
	i := sort.Search(len(s.r), func(k int) bool { return s.r[k].Hi >= pn })
	if i < len(s.r) && s.r[i].Lo <= pn {
		return false // duplicate datagram
	}
	joinLeft := i > 0 && s.r[i-1].Hi+1 == pn
	joinRight := i < len(s.r) && pn+1 == s.r[i].Lo
	switch {
	case joinLeft && joinRight:
		s.r[i-1].Hi = s.r[i].Hi
		s.r = append(s.r[:i], s.r[i+1:]...)
	case joinLeft:
		s.r[i-1].Hi = pn
	case joinRight:
		s.r[i].Lo = pn
	default:
		s.r = append(s.r, wire.Range{})
		copy(s.r[i+1:], s.r[i:])
		s.r[i] = wire.Range{Lo: pn, Hi: pn}
	}
	if len(s.r) > s.maxKept {
		s.r = append(s.r[:0], s.r[len(s.r)-s.maxKept:]...)
	}
	return true
}

// Largest returns the highest packet number received.
func (s *pnRanges) Largest() (uint64, bool) {
	if len(s.r) == 0 {
		return 0, false
	}
	return s.r[len(s.r)-1].Hi, true
}

// Top returns up to n most recent intervals, highest first, into dst.
func (s *pnRanges) Top(dst []wire.Range, n int) []wire.Range {
	dst = dst[:0]
	for i := len(s.r) - 1; i >= 0 && len(dst) < n; i-- {
		dst = append(dst, s.r[i])
	}
	return dst
}
