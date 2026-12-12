// Package rtt is the round-trip-time estimator and retransmission timer of
// RFC 6298, with the ACK-delay correction of RFC 9002 §5.3.
package rtt

import "time"

// Timer bounds (proposal Table 3: granularity 1 ms, floor 200 ms, ceiling 60 s).
const (
	Granularity = time.Millisecond
	MinRTO      = 200 * time.Millisecond
	MaxRTO      = 60 * time.Second
	InitialRTO  = time.Second // RFC 6298 §2.1, before the first sample
)

// Estimator keeps smoothed RTT, RTT variation, minimum and latest RTT.
type Estimator struct {
	srtt, rttvar, minRTT, latest time.Duration
	samples                      int
}

// Update adds an RTT sample. ackDelay is the delay the receiver reported
// between receiving the packet and sending the ACK; it is subtracted only if
// that does not take the sample below the minimum RTT (RFC 9002 §5.3).
func (e *Estimator) Update(sample, ackDelay time.Duration) {
	if sample <= 0 {
		return
	}
	e.latest = sample
	if e.samples == 0 || sample < e.minRTT {
		e.minRTT = sample
	}
	adj := sample
	if sample-ackDelay >= e.minRTT {
		adj = sample - ackDelay
	}
	if e.samples == 0 {
		e.srtt = adj
		e.rttvar = adj / 2
	} else {
		d := e.srtt - adj
		if d < 0 {
			d = -d
		}
		e.rttvar = (3*e.rttvar + d) / 4 // β = 1/4
		e.srtt = (7*e.srtt + adj) / 8   // α = 1/8
	}
	e.samples++
}

// HasSample reports whether at least one sample was taken.
func (e *Estimator) HasSample() bool { return e.samples > 0 }

// SRTT returns the smoothed RTT.
func (e *Estimator) SRTT() time.Duration { return e.srtt }

// RTTVar returns the RTT variation.
func (e *Estimator) RTTVar() time.Duration { return e.rttvar }

// MinRTT returns the smallest RTT seen.
func (e *Estimator) MinRTT() time.Duration { return e.minRTT }

// Latest returns the most recent RTT sample.
func (e *Estimator) Latest() time.Duration { return e.latest }

// RTO returns the retransmission timeout before backoff:
// SRTT + max(G, 4·RTTVAR), bounded to [MinRTO, MaxRTO].
func (e *Estimator) RTO() time.Duration {
	if e.samples == 0 {
		return InitialRTO
	}
	v := 4 * e.rttvar
	if v < Granularity {
		v = Granularity
	}
	rto := e.srtt + v
	if rto < MinRTO {
		rto = MinRTO
	}
	if rto > MaxRTO {
		rto = MaxRTO
	}
	return rto
}

// Backoff returns the RTO doubled n times, capped at MaxRTO.
func (e *Estimator) Backoff(n int) time.Duration {
	rto := e.RTO()
	for i := 0; i < n && rto < MaxRTO; i++ {
		rto *= 2
	}
	if rto > MaxRTO {
		rto = MaxRTO
	}
	return rto
}
