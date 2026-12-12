// Package sender is the RUFT sender engine: handshake, windowed transmission,
// ACK processing, RFC 6298 retransmission timer, pluggable loss detection and
// teardown (proposal §4).
//
// Window. RUFT-base in this build uses a fixed window of 64 packets
// (≈ 77 kB), below the 125 kB bandwidth-delay product of the default path,
// so the sender never overflows the bottleneck queue and no congestive loss
// occurs. Congestion control is therefore not exercised by the H1
// experiments, and the loss detector is the only module that differs between
// RUFT-base and RUFT-M1.
package sender

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/lossdet"
	"github.com/msaadmurtaza538-wq/ruft/internal/rtt"
	"github.com/msaadmurtaza538-wq/ruft/internal/wire"
)

// Limits from proposal §4 (state machines).
const (
	SYNAttempts     = 6 // SYNs sent before giving up: 0.2+0.4+…+6.4 s ≈ 12.6 s (proposal F2)
	FINAttempts     = 8
	MaxConsecRTO    = 8
	DefaultWindow   = 64
	SYNInitialDelay = 200 * time.Millisecond
)

// Exit codes.
const (
	ExitOK       = 0
	ExitError    = 1
	ExitNoFINACK = 2 // all data acknowledged but FIN-ACK never arrived
)

// Config holds sender settings.
type Config struct {
	To       string // receiver address
	File     string
	Detector string // "pt" (baseline) or "qrw" (C1)
	Window   int    // packets in flight (default 64)
	Logf     func(format string, args ...any)
	Trace    io.Writer // optional per-event CSV trace (loss declarations, RTOs)
	// LateRTT also takes an RTT sample when a packet that was declared lost is
	// acknowledged later under its own packet number. Off by default: the
	// official Stage 3 results (H1) were measured without it. It is the
	// post-hoc fix for the limitation found on the reorder10 profile, where
	// RTT samples came almost only from packets that were not overtaken, so
	// SRTT (and with it C1's upper clamp) was biased low. Packet numbers are
	// unique, so such a late sample is still unambiguous.
	LateRTT bool
}

// Result summarises one transfer, printed as the RESULT line.
type Result struct {
	Status           string // OK, MISMATCH, NO_FINACK, ABORT
	Detector         string
	Bytes            uint64
	Chunks           uint32
	Seconds          float64 // SYN sent to FIN-ACK received
	GoodputMbps      float64
	PktsSent         int
	Retx             int // retransmitted DATA frames
	LossFast         int // losses declared by the detector
	LossRTO          int // losses declared by the RTO
	RTOEvents        int
	SpuriousDetected int // declared lost, later acknowledged under the original packet number
	AcksRcvd         int
	SRTT, MinRTT     time.Duration
	RTTVar           time.Duration
	ReoWnd           time.Duration // final reordering window (C1)
	QRWSamples       int
}

func (r Result) String() string {
	ms := func(d time.Duration) float64 { return float64(d) / 1e6 }
	return fmt.Sprintf("RESULT role=send status=%s detector=%s bytes=%d chunks=%d seconds=%.4f goodput_mbps=%.3f pkts_sent=%d retx=%d loss_fast=%d loss_rto=%d rto_events=%d spurious_detected=%d acks_rcvd=%d srtt_ms=%.2f min_rtt_ms=%.2f rttvar_ms=%.2f reo_wnd_ms=%.2f qrw_samples=%d",
		r.Status, r.Detector, r.Bytes, r.Chunks, r.Seconds, r.GoodputMbps, r.PktsSent, r.Retx, r.LossFast, r.LossRTO,
		r.RTOEvents, r.SpuriousDetected, r.AcksRcvd, ms(r.SRTT), ms(r.MinRTT), ms(r.RTTVar), ms(r.ReoWnd), r.QRWSamples)
}

type tx struct {
	cfg    Config
	conn   *net.UDPConn
	det    lossdet.Detector
	est    rtt.Estimator
	res    Result
	f      *os.File
	size   uint64
	total  uint32
	digest [32]byte
	connID uint64
	nextPN uint64
	out    []byte

	nextChunk  uint32 // next never-sent chunk
	sentOnce   []bool
	chunkAcked []bool
	ackedCnt   uint32
	retxQ      []uint32
	flowLimit  uint32

	outstanding []*lossdet.Pkt // in packet-number order; acked/lost entries are compacted away
	lostRecent  []*lossdet.Pkt // declared lost, kept to detect spurious declarations
	inflight    int
	largest     uint64
	anyAcked    bool

	lossTimer  time.Time
	rtoArmedAt time.Time
	backoff    int
	consecRTO  int
}

// Run sends one file and returns its result and exit code.
func Run(cfg Config) (Result, int) {
	if cfg.Window <= 0 {
		cfg.Window = DefaultWindow
	}
	if cfg.Detector == "" {
		cfg.Detector = "pt"
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	det, err := lossdet.New(cfg.Detector)
	if err != nil {
		return Result{Status: "ABORT"}, fail(cfg, err)
	}
	t := &tx{cfg: cfg, det: det, out: make([]byte, wire.MaxDatagram+64)}
	t.res.Detector = det.Name()
	res, code := t.run()
	res.Detector = det.Name()
	res.SRTT, res.MinRTT, res.RTTVar = t.est.SRTT(), t.est.MinRTT(), t.est.RTTVar()
	if t.est.HasSample() {
		res.ReoWnd = det.Window(time.Now(), &t.est)
	}
	if q, ok := det.(*lossdet.QRW); ok {
		res.QRWSamples = q.Samples
	}
	return res, code
}

func fail(cfg Config, err error) int {
	cfg.Logf("error: %v", err)
	return ExitError
}

func (t *tx) run() (Result, int) {
	f, err := os.Open(t.cfg.File)
	if err != nil {
		return t.abort(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return t.abort(err)
	}
	t.f, t.size = f, uint64(st.Size())
	t.total = uint32((t.size + wire.ChunkSize - 1) / wire.ChunkSize)
	t.res.Bytes, t.res.Chunks = t.size, t.total
	t.sentOnce = make([]bool, t.total)
	t.chunkAcked = make([]bool, t.total)

	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, int64(t.size))); err != nil {
		return t.abort(err)
	}
	copy(t.digest[:], h.Sum(nil))

	raddr, err := net.ResolveUDPAddr("udp", t.cfg.To)
	if err != nil {
		return t.abort(err)
	}
	if t.conn, err = net.DialUDP("udp", nil, raddr); err != nil {
		return t.abort(err)
	}
	defer t.conn.Close()
	_ = t.conn.SetReadBuffer(4 << 20)
	_ = t.conn.SetWriteBuffer(4 << 20)

	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return t.abort(err)
	}
	t.connID = binary.BigEndian.Uint64(id[:])

	start := time.Now()
	if err := t.handshake(); err != nil {
		return t.abort(err)
	}
	if err := t.transfer(); err != nil {
		return t.abort(err)
	}
	code := t.teardown()
	t.res.Seconds = time.Since(start).Seconds()
	if t.res.Seconds > 0 {
		t.res.GoodputMbps = float64(t.size) * 8 / t.res.Seconds / 1e6
	}
	return t.res, code
}

func (t *tx) abort(err error) (Result, int) {
	t.res.Status = "ABORT"
	t.cfg.Logf("abort: %v", err)
	return t.res, ExitError
}

func (t *tx) hdr(flags uint8) wire.Header {
	t.nextPN++
	return wire.Header{Flags: flags, ConnID: t.connID, PN: t.nextPN}
}

func (t *tx) write(n int) {
	if _, err := t.conn.Write(t.out[:n]); err != nil {
		// ICMP port unreachable (receiver not up yet) surfaces here: ignore, timers retry.
		t.cfg.Logf("send: %v", err)
	}
}

// read waits until deadline for one valid frame of this connection.
func (t *tx) read(buf []byte, deadline time.Time) (wire.Header, []byte, bool) {
	for {
		_ = t.conn.SetReadDeadline(deadline)
		n, err := t.conn.Read(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return wire.Header{}, nil, false
			}
			if time.Now().After(deadline) {
				return wire.Header{}, nil, false
			}
			continue // e.g. connection refused from an earlier send
		}
		h, p, err := wire.Decode(buf[:n])
		if err != nil || h.ConnID != t.connID {
			continue
		}
		return h, p, true
	}
}

// ---------------------------------------------------------------- handshake

func (t *tx) handshake() error {
	buf := make([]byte, 2048)
	syn := wire.SYN{Version: wire.Version, ChunkSize: wire.ChunkSize, FileSize: t.size, Name: filepath.Base(t.cfg.File)}
	sentAt := map[uint64]time.Time{}
	wait := SYNInitialDelay
	for attempt := 0; attempt < SYNAttempts; attempt++ {
		h := t.hdr(0)
		n := wire.PutSYN(t.out, h, syn)
		sentAt[h.PN] = time.Now()
		t.write(n)
		deadline := time.Now().Add(wait)
		for {
			rh, p, ok := t.read(buf, deadline)
			if !ok {
				break
			}
			if rh.Type != wire.TypeSYNACK {
				continue
			}
			sa, err := wire.ParseSYNACK(p)
			if err != nil {
				continue
			}
			if at, ok := sentAt[sa.EchoPN]; ok {
				t.est.Update(time.Since(at), 0) // unambiguous: the SYN-ACK echoes the SYN's packet number
			}
			t.flowLimit = sa.FlowLimit
			t.cfg.Logf("connected: conn=%016x rtt=%v window=%d detector=%s", t.connID, t.est.Latest(), t.cfg.Window, t.det.Name())
			return nil
		}
		wait *= 2
	}
	return fmt.Errorf("no SYN-ACK after %d attempts", SYNAttempts)
}

// ---------------------------------------------------------------- data

func (t *tx) transfer() error {
	buf := make([]byte, 2048)
	for t.ackedCnt < t.total {
		now := time.Now()
		t.fill(now)

		var dl time.Time
		if !t.lossTimer.IsZero() {
			dl = t.lossTimer
		}
		if rd := t.rtoDeadline(); !rd.IsZero() && (dl.IsZero() || rd.Before(dl)) {
			dl = rd
		}
		if dl.IsZero() {
			dl = now.Add(time.Second) // nothing in flight (flow-control stall): poll
		}
		h, p, ok := t.read(buf, dl)
		now = time.Now()
		if ok && h.Type == wire.TypeACK {
			if a, err := wire.ParseACK(p); err == nil {
				t.onAck(&a, now)
			}
		}
		// Timers (also checked after every ACK: a busy ACK stream must not starve them).
		if !t.lossTimer.IsZero() && !now.Before(t.lossTimer) {
			t.detect(now)
		}
		if rd := t.rtoDeadline(); !rd.IsZero() && !now.Before(rd) {
			if err := t.onRTO(now); err != nil {
				return err
			}
		}
	}
	return nil
}

// fill sends DATA while the window and the receiver's flow-control limit allow.
func (t *tx) fill(now time.Time) {
	for t.inflight < t.cfg.Window {
		c, ok := t.nextToSend()
		if !ok {
			return
		}
		t.sendChunk(c, now)
	}
}

func (t *tx) nextToSend() (uint32, bool) {
	for len(t.retxQ) > 0 {
		c := t.retxQ[0]
		t.retxQ = t.retxQ[1:]
		if !t.chunkAcked[c] {
			return c, true
		}
	}
	if t.nextChunk < t.total && t.nextChunk < t.flowLimit {
		c := t.nextChunk
		t.nextChunk++
		return c, true
	}
	return 0, false
}

func (t *tx) sendChunk(c uint32, now time.Time) {
	off := int64(c) * wire.ChunkSize
	ln := wire.ChunkSize
	if rem := int64(t.size) - off; rem < int64(ln) {
		ln = int(rem)
	}
	data := t.out[wire.HeaderLen+4 : wire.HeaderLen+4+ln]
	if _, err := t.f.ReadAt(data, off); err != nil && err != io.EOF {
		t.cfg.Logf("read: %v", err)
	}
	retx := t.sentOnce[c]
	var flags uint8
	if retx {
		flags = wire.FlagRetx
		t.res.Retx++
	}
	h := t.hdr(flags)
	n := wire.PutDATA(t.out, h, c, data)
	t.write(n)
	t.sentOnce[c] = true
	t.res.PktsSent++
	if t.inflight == 0 {
		t.rtoArmedAt = now // RFC 6298 (5.1): start the timer when sending into an empty flight
	}
	t.inflight++
	t.outstanding = append(t.outstanding, &lossdet.Pkt{PN: h.PN, Chunk: c, SentAt: now, Retx: retx})
}

func (t *tx) onAck(a *wire.ACK, now time.Time) {
	t.res.AcksRcvd++
	tAck := now.Add(-time.Duration(a.DelayUs) * time.Microsecond)
	newData := false

	var newly []*lossdet.Pkt
	ack := func(p *lossdet.Pkt) {
		wasLost := p.Lost
		p.Acked = true
		if !wasLost {
			t.inflight--
			// Every transmission has its own packet number, so every ACK gives
			// an unambiguous RTT sample (no Karn ambiguity). The ACK delay is
			// known only for the largest acknowledged packet; other packets in
			// an ACK were acknowledged at once (gap or reordering).
			var ad time.Duration
			if p.PN == a.Largest {
				ad = time.Duration(a.DelayUs) * time.Microsecond
			}
			t.est.Update(now.Sub(p.SentAt), ad)
		} else {
			if t.cfg.LateRTT {
				t.est.Update(now.Sub(p.SentAt), 0)
			}
			t.res.SpuriousDetected++
			t.trace(now, "spurious", p)
		}
		t.det.OnAcked(p, tAck, &t.est) // p.Lost still true here for spurious declarations
		if !t.chunkAcked[p.Chunk] {
			t.chunkAcked[p.Chunk] = true
			t.ackedCnt++
			newData = true
		}
		newly = append(newly, p)
	}
	for _, p := range t.outstanding {
		if !p.Acked && !p.Lost && a.Contains(p.PN) {
			ack(p)
		}
	}
	for _, p := range t.lostRecent {
		if !p.Acked && a.Contains(p.PN) {
			ack(p)
		}
	}
	if !t.anyAcked || a.Largest > t.largest {
		t.largest, t.anyAcked = a.Largest, true
	}
	// Every unacked packet sent before a newly acknowledged one has been
	// overtaken: count it (PT) and remember when it first happened (C1).
	if len(newly) > 0 {
		maxNew := newly[0].PN
		for _, q := range newly {
			if q.PN > maxNew {
				maxNew = q.PN
			}
		}
		for _, p := range t.outstanding {
			if p.PN >= maxNew {
				break
			}
			if p.Acked || p.Lost {
				continue
			}
			for _, q := range newly {
				if q.PN > p.PN {
					p.LaterAcked++
				}
			}
			if p.OvertakenAt.IsZero() {
				p.OvertakenAt = tAck
			}
		}
	}
	if a.FlowLimit > t.flowLimit {
		t.flowLimit = a.FlowLimit
	}
	if newData {
		t.backoff, t.consecRTO = 0, 0
		t.rtoArmedAt = now // RFC 6298 (5.3): restart on an ACK of new data
	}
	t.detect(now)
	t.compact(now)
}

func (t *tx) detect(now time.Time) {
	if !t.anyAcked {
		t.lossTimer = time.Time{}
		return
	}
	lost, next := t.det.DetectLost(t.outstanding, t.largest, now, &t.est)
	for _, p := range lost {
		t.declareLost(p, now, false)
	}
	t.lossTimer = next
}

func (t *tx) declareLost(p *lossdet.Pkt, now time.Time, byRTO bool) {
	p.Lost = true
	t.inflight--
	t.lostRecent = append(t.lostRecent, p)
	if byRTO {
		t.res.LossRTO++
		t.trace(now, "lost_rto", p)
	} else {
		t.res.LossFast++
		t.trace(now, "lost_fast", p)
	}
	if !t.chunkAcked[p.Chunk] {
		t.retxQ = append(t.retxQ, p.Chunk)
	}
}

func (t *tx) rtoDeadline() time.Time {
	if t.inflight == 0 {
		return time.Time{}
	}
	return t.rtoArmedAt.Add(t.est.Backoff(t.backoff))
}

// onRTO declares lost every packet in flight older than the current RTO (at
// least the oldest one), backs the timer off and aborts after 8 RTOs in a row.
func (t *tx) onRTO(now time.Time) error {
	t.res.RTOEvents++
	t.consecRTO++
	if t.consecRTO > MaxConsecRTO {
		return fmt.Errorf("%d consecutive RTOs without a new ACK", MaxConsecRTO)
	}
	rto := t.est.Backoff(t.backoff)
	first := true
	for _, p := range t.outstanding {
		if p.Acked || p.Lost {
			continue
		}
		if first || now.Sub(p.SentAt) >= rto {
			t.declareLost(p, now, true)
			first = false
		}
	}
	t.backoff++
	t.rtoArmedAt = now
	return nil
}

// compact drops finished entries from the flight list and forgets old loss
// declarations (a late ACK cannot arrive long after 4 RTTs).
func (t *tx) compact(now time.Time) {
	if len(t.outstanding) > 2*t.cfg.Window+64 || (len(t.outstanding) > 0 && (t.outstanding[0].Acked || t.outstanding[0].Lost)) {
		k := 0
		for _, p := range t.outstanding {
			if !p.Acked && !p.Lost {
				t.outstanding[k] = p
				k++
			}
		}
		for i := k; i < len(t.outstanding); i++ {
			t.outstanding[i] = nil
		}
		t.outstanding = t.outstanding[:k]
	}
	keep := 2*time.Second + 4*t.est.SRTT()
	k := 0
	for _, p := range t.lostRecent {
		if !p.Acked && now.Sub(p.SentAt) < keep {
			t.lostRecent[k] = p
			k++
		}
	}
	for i := k; i < len(t.lostRecent); i++ {
		t.lostRecent[i] = nil
	}
	t.lostRecent = t.lostRecent[:k]
}

func (t *tx) trace(now time.Time, ev string, p *lossdet.Pkt) {
	if t.cfg.Trace == nil {
		return
	}
	fmt.Fprintf(t.cfg.Trace, "%d,%s,%d,%d,%t,%.3f,%.3f\n", now.UnixMicro(), ev, p.PN, p.Chunk, p.Retx,
		float64(t.est.SRTT())/1e6, float64(t.det.Window(now, &t.est))/1e6)
}

// ---------------------------------------------------------------- teardown

func (t *tx) teardown() int {
	buf := make([]byte, 2048)
	for attempt := 0; attempt < FINAttempts; attempt++ {
		n := wire.PutFIN(t.out, t.hdr(0), wire.FIN{Digest: t.digest, TotalChunks: t.total})
		t.write(n)
		deadline := time.Now().Add(t.est.Backoff(attempt))
		for {
			h, p, ok := t.read(buf, deadline)
			if !ok {
				break
			}
			if h.Type != wire.TypeFINACK {
				continue // late ACKs
			}
			st, err := wire.ParseFINACK(p)
			if err != nil {
				continue
			}
			if st == wire.StatusOK {
				t.res.Status = "OK"
				return ExitOK
			}
			t.res.Status = "MISMATCH"
			return ExitError
		}
	}
	t.res.Status = "NO_FINACK"
	return ExitNoFINACK
}
