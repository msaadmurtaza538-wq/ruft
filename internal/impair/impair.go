// Package impair is a small user-space UDP impairment relay: forward-path
// delay with normal jitter and random loss, reverse-path delay. It is NOT the
// evaluation testbed (that is tc netem in network namespaces, tests/testbed.sh);
// it exists for unit/integration tests and for machines without root.
package impair

import (
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Config describes the emulated path.
type Config struct {
	FwdDelay  time.Duration // client → server
	FwdJitter time.Duration // standard deviation of a normal distribution
	FwdLoss   float64       // probability in [0,1]
	FwdSkip   float64       // probability a packet skips the delay (like netem "reorder")
	RevDelay  time.Duration // server → client
	RevLoss   float64
	Seed      int64
}

// Stats counts relayed and dropped datagrams.
type Stats struct {
	FwdIn, FwdDropped, RevIn, RevDropped atomic.Int64
}

// Relay listens on conn and forwards to target.
type Relay struct {
	cfg    Config
	conn   *net.UDPConn
	target *net.UDPAddr
	up     *net.UDPConn // socket toward the server
	mu     sync.Mutex
	rng    *rand.Rand
	client atomic.Pointer[net.UDPAddr]
	Stats  Stats
	done   chan struct{}
}

// Start begins relaying between clients of conn and target.
func Start(conn *net.UDPConn, target *net.UDPAddr, cfg Config) (*Relay, error) {
	up, err := net.DialUDP("udp", nil, target)
	if err != nil {
		return nil, err
	}
	r := &Relay{cfg: cfg, conn: conn, target: target, up: up, rng: rand.New(rand.NewSource(cfg.Seed)), done: make(chan struct{})}
	go r.forward()
	go r.reverse()
	return r, nil
}

// Close stops the relay.
func (r *Relay) Close() {
	close(r.done)
	r.conn.Close()
	r.up.Close()
}

func (r *Relay) sample(loss float64, delay, jitter time.Duration) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if loss > 0 && r.rng.Float64() < loss {
		return 0, false
	}
	d := delay
	if jitter > 0 {
		d += time.Duration(r.rng.NormFloat64() * float64(jitter))
	}
	if d < 0 {
		d = 0
	}
	return d, true
}

func (r *Relay) forward() {
	buf := make([]byte, 65536)
	for {
		n, addr, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		r.client.Store(addr)
		r.Stats.FwdIn.Add(1)
		d, ok := r.sample(r.cfg.FwdLoss, r.cfg.FwdDelay, r.cfg.FwdJitter)
		if !ok {
			r.Stats.FwdDropped.Add(1)
			continue
		}
		if r.cfg.FwdSkip > 0 {
			r.mu.Lock()
			if r.rng.Float64() < r.cfg.FwdSkip {
				d = 0
			}
			r.mu.Unlock()
		}
		pkt := append([]byte(nil), buf[:n]...)
		time.AfterFunc(d, func() { r.up.Write(pkt) })
	}
}

func (r *Relay) reverse() {
	buf := make([]byte, 65536)
	for {
		n, err := r.up.Read(buf)
		if err != nil {
			select {
			case <-r.done:
				return
			default:
				continue // e.g. connection refused before the server is up
			}
		}
		r.Stats.RevIn.Add(1)
		d, ok := r.sample(r.cfg.RevLoss, r.cfg.RevDelay, 0)
		if !ok {
			r.Stats.RevDropped.Add(1)
			continue
		}
		c := r.client.Load()
		if c == nil {
			continue
		}
		pkt := append([]byte(nil), buf[:n]...)
		time.AfterFunc(d, func() { r.conn.WriteToUDP(pkt, c) })
	}
}
