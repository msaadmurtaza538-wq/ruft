// Package receiver is the RUFT receiver engine: handshake, file I/O,
// ACK generation, flow control, integrity check and teardown (proposal §4).
//
// The receiver also produces the ground truth for the main metric of H1: a
// DATA frame flagged as a retransmission that arrives for a chunk the
// receiver already holds is a spurious retransmission.
package receiver

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/wire"
)

// Config holds receiver settings.
type Config struct {
	Listen      string        // UDP address to listen on, e.g. 10.0.3.2:9000
	Conn        *net.UDPConn  // optional pre-opened socket (tests); overrides Listen
	OutDir      string        // directory the file is written to
	FlowWindow  uint32        // chunks accepted beyond the cumulative index (default 4096)
	AckDelay    time.Duration // maximum delayed-ACK time (default 25 ms)
	IdleTimeout time.Duration // abort after this long without a valid packet once started (default 30 s)
	Wait        time.Duration // give up if no SYN arrives within this time (0 = wait forever)
	Linger      time.Duration // stay after FIN-ACK to answer repeated FINs (default 2 s)
	MaxFileSize uint64        // refuse larger files (default 8 GiB)
	Logf        func(format string, args ...any)
}

// Result summarises one transfer, printed as the RESULT line.
type Result struct {
	Status       string // OK, MISMATCH, ABORT
	File         string
	Bytes        uint64
	Chunks       uint32
	Seconds      float64 // first DATA to FIN
	DataPkts     int     // distinct DATA packets received
	RetxArrivals int     // DATA frames flagged as retransmissions
	SpuriousRx   int     // retransmissions of chunks already held (spurious)
	DupChunks    int     // all arrivals of chunks already held
	DupDatagrams int     // the same packet number received twice (network duplication)
	Reordered    int     // packets that arrived after a higher packet number
	BadPkts      int     // failed CRC/length/validation
	FlowDrops    int     // DATA beyond the advertised flow-control limit
	AcksSent     int
}

// ReorderRate is the share of DATA packets overtaken by a later one.
func (r Result) ReorderRate() float64 {
	if r.DataPkts == 0 {
		return 0
	}
	return float64(r.Reordered) / float64(r.DataPkts)
}

// SpuriousRatio is spurious retransmissions per data chunk.
func (r Result) SpuriousRatio() float64 {
	if r.Chunks == 0 {
		return 0
	}
	return float64(r.SpuriousRx) / float64(r.Chunks)
}

func (r Result) String() string {
	return fmt.Sprintf("RESULT role=recv status=%s file=%s bytes=%d chunks=%d seconds=%.4f data_pkts=%d retx_rx=%d spurious_rx=%d spurious_ratio=%.4f dup_chunks=%d dup_datagrams=%d reordered=%d reorder_rate=%.4f bad_pkts=%d flow_drops=%d acks_sent=%d",
		r.Status, r.File, r.Bytes, r.Chunks, r.Seconds, r.DataPkts, r.RetxArrivals, r.SpuriousRx, r.SpuriousRatio(),
		r.DupChunks, r.DupDatagrams, r.Reordered, r.ReorderRate(), r.BadPkts, r.FlowDrops, r.AcksSent)
}

type rx struct {
	cfg  Config
	conn *net.UDPConn
	res  Result
	out  []byte

	started  bool
	peer     *net.UDPAddr
	connID   uint64
	pn       uint64 // receiver's own packet numbers
	f        *os.File
	path     string
	part     string
	size     uint64
	total    uint32
	have     []bool
	got      uint32
	cum      uint32
	ranges   *pnRanges
	maxPN    uint64
	anyData  bool
	largeAt  time.Time
	firstAt  time.Time
	lastSeen time.Time

	ackPending int
	ackDue     time.Time
	rangeBuf   []wire.Range

	finDone   bool
	finStatus uint8
	lingerEnd time.Time
}

// Run receives one file and returns its result. The error is non-nil when the
// transfer did not complete with a verified SHA-256 digest.
func Run(cfg Config) (Result, error) {
	if cfg.FlowWindow == 0 {
		cfg.FlowWindow = 4096
	}
	if cfg.AckDelay == 0 {
		cfg.AckDelay = 25 * time.Millisecond
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 30 * time.Second
	}
	if cfg.Linger == 0 {
		cfg.Linger = 2 * time.Second
	}
	if cfg.MaxFileSize == 0 {
		cfg.MaxFileSize = 8 << 30
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return Result{Status: "ABORT"}, err
	}
	conn := cfg.Conn
	if conn == nil {
		addr, err := net.ResolveUDPAddr("udp", cfg.Listen)
		if err != nil {
			return Result{Status: "ABORT"}, err
		}
		if conn, err = net.ListenUDP("udp", addr); err != nil {
			return Result{Status: "ABORT"}, err
		}
		defer conn.Close()
	}
	_ = conn.SetReadBuffer(8 << 20)
	_ = conn.SetWriteBuffer(1 << 20)
	r := &rx{cfg: cfg, conn: conn, out: make([]byte, wire.MaxDatagram+64), ranges: newPNRanges(), rangeBuf: make([]wire.Range, 0, wire.MaxRanges)}
	return r.loop()
}

func (r *rx) loop() (Result, error) {
	buf := make([]byte, 2048)
	start := time.Now()
	for {
		// Next timer: delayed ACK, linger end, idle abort, or initial wait.
		var dl time.Time
		pick := func(t time.Time) {
			if !t.IsZero() && (dl.IsZero() || t.Before(dl)) {
				dl = t
			}
		}
		if r.ackPending > 0 {
			pick(r.ackDue)
		}
		if r.finDone {
			pick(r.lingerEnd)
		}
		if r.started {
			pick(r.lastSeen.Add(r.cfg.IdleTimeout))
		} else if r.cfg.Wait > 0 {
			pick(start.Add(r.cfg.Wait))
		}
		_ = r.conn.SetReadDeadline(dl)

		n, addr, err := r.conn.ReadFromUDP(buf)
		now := time.Now()
		if err != nil {
			var ne net.Error
			if !(errors.As(err, &ne) && ne.Timeout()) {
				r.res.Status = "ABORT"
				return r.finish(), err
			}
		} else {
			r.handle(buf[:n], addr, now)
		}

		// Timers.
		if r.ackPending > 0 && !now.Before(r.ackDue) {
			r.sendAck(now)
		}
		if r.finDone && !now.Before(r.lingerEnd) {
			res := r.finish()
			if r.finStatus == wire.StatusOK {
				return res, nil
			}
			return res, errors.New("SHA-256 mismatch")
		}
		if r.started && !r.finDone && now.Sub(r.lastSeen) >= r.cfg.IdleTimeout {
			r.res.Status = "ABORT"
			r.cfg.Logf("no valid packet for %v: aborting, partial file kept as %s", r.cfg.IdleTimeout, r.part)
			return r.finish(), fmt.Errorf("idle timeout after %v", r.cfg.IdleTimeout)
		}
		if !r.started && r.cfg.Wait > 0 && now.Sub(start) >= r.cfg.Wait {
			r.res.Status = "ABORT"
			return r.finish(), fmt.Errorf("no SYN within %v", r.cfg.Wait)
		}
	}
}

func (r *rx) finish() Result {
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
	r.res.Chunks = r.total
	r.res.Bytes = r.size
	return r.res
}

func (r *rx) send(n int) {
	if _, err := r.conn.WriteToUDP(r.out[:n], r.peer); err != nil {
		r.cfg.Logf("send: %v", err)
	}
}

func (r *rx) hdr() wire.Header {
	r.pn++
	return wire.Header{ConnID: r.connID, PN: r.pn}
}

func (r *rx) handle(b []byte, addr *net.UDPAddr, now time.Time) {
	h, p, err := wire.Decode(b)
	if err != nil {
		r.res.BadPkts++
		return
	}
	if r.started && (h.ConnID != r.connID || !addr.IP.Equal(r.peer.IP) || addr.Port != r.peer.Port) {
		return // other or stale connection: dropped silently
	}
	switch h.Type {
	case wire.TypeSYN:
		r.onSYN(h, p, addr, now)
	case wire.TypeDATA:
		if r.started && !r.finDone {
			r.onDATA(h, p, now)
		}
	case wire.TypeFIN:
		if r.started {
			r.onFIN(p, now)
		}
	}
}

func validName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	return filepath.Base(name) == name
}

func (r *rx) onSYN(h wire.Header, p []byte, addr *net.UDPAddr, now time.Time) {
	if r.started {
		// Retransmitted SYN: our SYN-ACK was lost. Answer again.
		n := wire.PutSYNACK(r.out, r.hdr(), wire.SYNACK{FlowLimit: r.cum + r.cfg.FlowWindow, EchoPN: h.PN})
		r.send(n)
		return
	}
	s, err := wire.ParseSYN(p)
	if err != nil || s.Version != wire.Version || s.ChunkSize != wire.ChunkSize || !validName(s.Name) || s.FileSize > r.cfg.MaxFileSize {
		r.res.BadPkts++
		r.cfg.Logf("refused SYN from %v: %+v (%v)", addr, s, err)
		return
	}
	path := filepath.Join(r.cfg.OutDir, s.Name)
	part := path + ".part"
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		r.cfg.Logf("open %s: %v", part, err)
		return
	}
	if err := f.Truncate(int64(s.FileSize)); err != nil {
		f.Close()
		r.cfg.Logf("truncate: %v", err)
		return
	}
	r.started, r.peer, r.connID = true, addr, h.ConnID
	r.f, r.path, r.part, r.size = f, path, part, s.FileSize
	r.total = uint32((s.FileSize + wire.ChunkSize - 1) / wire.ChunkSize)
	r.have = make([]bool, r.total)
	r.lastSeen = now
	r.res.File = s.Name
	r.cfg.Logf("SYN from %v: %s, %d bytes, %d chunks", addr, s.Name, s.FileSize, r.total)
	n := wire.PutSYNACK(r.out, r.hdr(), wire.SYNACK{FlowLimit: r.cfg.FlowWindow, EchoPN: h.PN})
	r.send(n)
}

func (r *rx) chunkLen(c uint32) int {
	off := uint64(c) * wire.ChunkSize
	if r.size-off < wire.ChunkSize {
		return int(r.size - off)
	}
	return wire.ChunkSize
}

func (r *rx) onDATA(h wire.Header, p []byte, now time.Time) {
	c, data, err := wire.ParseDATA(p)
	if err != nil || c >= r.total || len(data) != r.chunkLen(c) {
		r.res.BadPkts++
		return
	}
	r.lastSeen = now
	if c >= r.cum+r.cfg.FlowWindow {
		r.res.FlowDrops++ // beyond the advertised limit: not acknowledged
		return
	}
	prevLargest, had := r.ranges.Largest()
	if !r.ranges.Add(h.PN) {
		r.res.DupDatagrams++
		r.sendAck(now)
		return
	}
	if r.firstAt.IsZero() {
		r.firstAt = now
	}
	r.res.DataPkts++
	inOrder := !had || h.PN == prevLargest+1
	if had && h.PN < prevLargest {
		r.res.Reordered++
	}
	if !had || h.PN > prevLargest {
		r.largeAt = now
	}
	retx := h.Flags&wire.FlagRetx != 0
	if retx {
		r.res.RetxArrivals++
	}
	if r.have[c] {
		r.res.DupChunks++
		if retx {
			r.res.SpuriousRx++
		}
	} else {
		if _, err := r.f.WriteAt(data, int64(c)*wire.ChunkSize); err != nil {
			r.cfg.Logf("write: %v", err)
			r.res.Status = "ABORT"
			return
		}
		r.have[c] = true
		r.got++
		for r.cum < r.total && r.have[r.cum] {
			r.cum++
		}
	}
	// ACK policy (proposal Table 3): every second packet, at once on a gap or
	// reordering (and when the file is complete), otherwise within 25 ms.
	r.ackPending++
	if !inOrder || r.ackPending >= 2 || r.got == r.total {
		r.sendAck(now)
	} else if r.ackPending == 1 {
		r.ackDue = now.Add(r.cfg.AckDelay)
	}
}

func (r *rx) sendAck(now time.Time) {
	largest, ok := r.ranges.Largest()
	if !ok {
		return
	}
	r.rangeBuf = r.ranges.Top(r.rangeBuf, wire.MaxRanges)
	delay := now.Sub(r.largeAt).Microseconds()
	if delay < 0 {
		delay = 0
	}
	a := wire.ACK{
		Largest:   largest,
		DelayUs:   uint32(delay),
		FlowLimit: r.cum + r.cfg.FlowWindow,
		CumChunk:  r.cum,
		Ranges:    r.rangeBuf,
	}
	n := wire.PutACK(r.out, r.hdr(), a)
	r.send(n)
	r.res.AcksSent++
	r.ackPending = 0
	r.ackDue = time.Time{}
}

func (r *rx) onFIN(p []byte, now time.Time) {
	r.lastSeen = now
	if r.finDone {
		n := wire.PutFINACK(r.out, r.hdr(), r.finStatus) // repeated FIN: answer from cache
		r.send(n)
		return
	}
	fin, err := wire.ParseFIN(p)
	if err != nil {
		r.res.BadPkts++
		return
	}
	if r.got < r.total {
		r.sendAck(now) // sender is ahead of us; tell it what we have
		return
	}
	if r.anyData = r.total > 0; r.anyData {
		r.res.Seconds = now.Sub(r.firstAt).Seconds()
	}
	status := wire.StatusMismatch
	if fin.TotalChunks == r.total {
		if d, err := r.digest(); err == nil && d == fin.Digest {
			status = wire.StatusOK
		} else if err != nil {
			r.cfg.Logf("digest: %v", err)
		}
	}
	r.f.Close()
	r.f = nil
	if status == wire.StatusOK {
		if err := os.Rename(r.part, r.path); err != nil {
			r.cfg.Logf("rename: %v", err)
			status = wire.StatusMismatch
		}
	}
	if status == wire.StatusOK {
		r.res.Status = "OK"
	} else {
		r.res.Status = "MISMATCH"
		r.cfg.Logf("SHA-256 mismatch: partial file kept as %s", r.part)
	}
	r.finDone, r.finStatus = true, status
	r.lingerEnd = now.Add(r.cfg.Linger)
	n := wire.PutFINACK(r.out, r.hdr(), status)
	r.send(n)
}

// digest hashes the received file from disk in file order.
func (r *rx) digest() ([32]byte, error) {
	var d [32]byte
	if err := r.f.Sync(); err != nil {
		return d, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(r.f, 0, int64(r.size))); err != nil {
		return d, err
	}
	copy(d[:], h.Sum(nil))
	return d, nil
}

// Stdlog returns a Logf that writes to standard error with a prefix.
func Stdlog(prefix string) func(string, ...any) {
	l := log.New(os.Stderr, prefix, log.Lmicroseconds)
	return l.Printf
}
