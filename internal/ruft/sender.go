package ruft

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	rtoMin        = 200 * time.Millisecond
	rtoMax        = 60 * time.Second
	rtoInit       = 500 * time.Millisecond
	ctrlRetry     = 200 * time.Millisecond
	maxCtrlWait   = 30 * time.Second
	minCwndPkts   = 8.0
	paceBurstLead = 2 * time.Millisecond
)

type SendConfig struct {
	To         string
	FilePath   string
	Detector   DetectorKind
	ChunkSize  int
	CC         string // "aimd" or "fixed"
	InitCwnd   int
	MaxCwnd    int
	Pacing     bool
	JitterMs   float64
	MetricsCSV string
}

type SendStats struct {
	Detector         DetectorKind
	CC               string
	Bytes            uint64
	BytesSent        uint64
	TotalChunks      uint32
	Transmissions    uint64
	Retransmissions  uint64
	SpuriousRetx     uint64
	Arrivals         uint64
	Reordered        uint64
	ReorderingRate   float64
	DurationSeconds  float64
	GoodputMbps      float64
	Completed        bool
}

type sentPkt struct {
	chunk      uint32
	sentAt     time.Time
	retx       bool
	acked      bool
	lost       bool
	laterAcked int
	overtaken  time.Time
	recvSeen   bool
}

func SendFile(cfg SendConfig) (SendStats, error) {
	if cfg.ChunkSize <= 0 {
		cfg.ChunkSize = DefaultChunkSize
	}
	if cfg.InitCwnd <= 0 {
		cfg.InitCwnd = 10
	}
	if cfg.MaxCwnd <= 0 {
		cfg.MaxCwnd = 512
	}
	if cfg.CC == "" {
		cfg.CC = "aimd"
	}

	data, err := os.ReadFile(cfg.FilePath)
	if err != nil {
		return SendStats{}, err
	}
	fileHash := sha256.Sum256(data)
	fileSize := uint64(len(data))
	totalChunks := uint32((fileSize + uint64(cfg.ChunkSize) - 1) / uint64(cfg.ChunkSize))
	if fileSize == 0 {
		totalChunks = 0
	}

	connID, err := NewConnID()
	if err != nil {
		return SendStats{}, err
	}

	raddr, err := net.ResolveUDPAddr("udp", cfg.To)
	if err != nil {
		return SendStats{}, err
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return SendStats{}, err
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(4 << 20)
	_ = conn.SetWriteBuffer(4 << 20)

	startTime := time.Now()

	// 1. Handshake: SYN -> SYN_ACK
	synPkt := EncodeSYN(SynMsg{
		ConnID:      connID,
		FileSize:    fileSize,
		ChunkSize:   uint32(cfg.ChunkSize),
		TotalChunks: totalChunks,
		SHA256:      fileHash,
		Filename:    filepath.Base(cfg.FilePath),
	})
	if err := exchangeCtrl(conn, synPkt, func(b []byte) bool {
		id, err := DecodeSYNACK(b)
		return err == nil && id == connID
	}); err != nil {
		return SendStats{}, fmt.Errorf("handshake failed: %w", err)
	}

	// 2. Data transfer
	detector := NewLossDetector(cfg.Detector)
	pkts := make([]sentPkt, 0, int(totalChunks)+64)
	chunkAcked := make([]bool, totalChunks)
	nAcked := uint32(0)
	nextNewChunk := uint32(0)
	retxQueue := make([]uint32, 0, 64)
	outstanding := make([]uint64, 0, cfg.MaxCwnd)

	var (
		hasRTT    bool
		latestRTT time.Duration
		minRTT    time.Duration
		srtt      time.Duration
		rttvar    time.Duration
		rto       = rtoInit
		cwnd      = float64(cfg.InitCwnd)
		ssthresh  = float64(cfg.MaxCwnd)
		recEndPN       uint64
		inRec          bool
		totalBytesSent uint64
		nextPace       = time.Now()
		lastProgress   = time.Now()
		sendBuf        = make([]byte, dataHdrSize+cfg.ChunkSize)
		recvBuf   = make([]byte, 2048)
		ackCh     = make(chan []byte, 4096)
		errCh     = make(chan error, 1)
		stopRead  = make(chan struct{})
	)

	// Background reader pushes incoming packets so the main loop can combine
	// ACK processing, RTO timers, and pacing without busy spinning.
	go func() {
		for {
			select {
			case <-stopRead:
				return
			default:
			}
			_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			n, err := conn.Read(recvBuf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				select {
				case <-stopRead:
					return
				case errCh <- err:
				}
				return
			}
			cp := make([]byte, n)
			copy(cp, recvBuf[:n])
			select {
			case ackCh <- cp:
			case <-stopRead:
				return
			}
		}
	}()

	onLoss := func(pn uint64) {
		if cfg.CC == "fixed" {
			return
		}
		if inRec && pn < recEndPN {
			return
		}
		inRec = true
		recEndPN = uint64(len(pkts))
		ssthresh = cwnd * 0.7
		if ssthresh < minCwndPkts {
			ssthresh = minCwndPkts
		}
		cwnd = ssthresh
	}

	declareLost := func(pn uint64) {
		p := &pkts[pn]
		if p.lost || p.acked {
			return
		}
		p.lost = true
		if !chunkAcked[p.chunk] {
			retxQueue = append(retxQueue, p.chunk)
		}
		onLoss(pn)
	}

	processACK := func(pkt []byte, now time.Time) {
		id, pn, err := DecodeACK(pkt)
		if err != nil || id != connID || pn >= uint64(len(pkts)) {
			return
		}
		p := &pkts[pn]
		p.recvSeen = true
		if p.acked {
			return
		}
		p.acked = true

		rtt := now.Sub(p.sentAt)
		if rtt < 0 {
			rtt = 0
		}
		latestRTT = rtt
		if !hasRTT {
			hasRTT = true
			minRTT = rtt
			srtt = rtt
			rttvar = rtt / 2
		} else {
			if rtt < minRTT {
				minRTT = rtt
			}
			diff := srtt - rtt
			if diff < 0 {
				diff = -diff
			}
			rttvar = time.Duration(0.75*float64(rttvar) + 0.25*float64(diff))
			srtt = time.Duration(0.875*float64(srtt) + 0.125*float64(rtt))
		}
		rto = srtt + 4*rttvar
		if rto < rtoMin {
			rto = rtoMin
		}
		if rto > rtoMax {
			rto = rtoMax
		}

		if !p.overtaken.IsZero() {
			detector.AddSample(now.Sub(p.overtaken), p.lost)
		}

		if !chunkAcked[p.chunk] {
			chunkAcked[p.chunk] = true
			nAcked++
			if cfg.CC != "fixed" {
				if inRec && pn >= recEndPN {
					inRec = false
				}
				if cwnd < ssthresh {
					cwnd += 1.0
				} else {
					cwnd += 1.0 / cwnd
				}
				if cwnd > float64(cfg.MaxCwnd) {
					cwnd = float64(cfg.MaxCwnd)
				}
			}
		}

		// Mark earlier outstanding packets as overtaken.
		for _, q := range outstanding {
			if q < pn {
				pq := &pkts[q]
				if !pq.acked && !pq.lost {
					pq.laterAcked++
					if pq.overtaken.IsZero() {
						pq.overtaken = now
					}
				}
			}
		}
	}

	compactOutstanding := func() {
		w := 0
		for _, pn := range outstanding {
			p := &pkts[pn]
			if !p.acked && !p.lost {
				outstanding[w] = pn
				w++
			}
		}
		outstanding = outstanding[:w]
	}

	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}

	for nAcked < totalChunks {
		now := time.Now()
		// Drain all available ACKs.
		drained := true
		for drained {
			select {
			case pkt := <-ackCh:
				processACK(pkt, now)
			case err := <-errCh:
				close(stopRead)
				return SendStats{}, err
			default:
				drained = false
			}
		}
		compactOutstanding()

		// Run loss detection.
		if hasRTT && len(outstanding) > 0 {
			reoWnd := detector.ReorderingWindow(minRTT, srtt)
			for _, q := range outstanding {
				pq := &pkts[q]
				if detector.ShouldDeclareLost(now, pq.sentAt, pq.laterAcked, latestRTT, reoWnd) {
					declareLost(q)
				}
			}
			compactOutstanding()
		}

		// Check RTO on oldest outstanding packet.
		if len(outstanding) > 0 {
			oldest := outstanding[0]
			if now.Sub(pkts[oldest].sentAt) > rto {
				declareLost(oldest)
				compactOutstanding()
				rto *= 2
				if rto > rtoMax {
					rto = rtoMax
				}
			}
		}

		// Fill congestion window, retransmissions first.
		winCap := int(cwnd)
		if winCap < 1 {
			winCap = 1
		}
		for len(outstanding) < winCap && (len(retxQueue) > 0 || nextNewChunk < totalChunks) {
			now = time.Now()
			if cfg.Pacing {
				if nextPace.After(now.Add(paceBurstLead)) {
					break
				}
			}

			var c uint32
			var isRetx bool
			found := false
			for len(retxQueue) > 0 {
				cand := retxQueue[0]
				retxQueue = retxQueue[1:]
				if !chunkAcked[cand] {
					c = cand
					isRetx = true
					found = true
					break
				}
			}
			if !found {
				if nextNewChunk >= totalChunks {
					break
				}
				c = nextNewChunk
				nextNewChunk++
				isRetx = false
			}

			off := int(c) * cfg.ChunkSize
			end := off + cfg.ChunkSize
			if end > len(data) {
				end = len(data)
			}
			pkt := EncodeDATA(sendBuf, connID, uint64(len(pkts)), c, data[off:end])
			if cfg.JitterMs > 0 {
				cp := make([]byte, len(pkt))
				copy(cp, pkt)
				delayMs := 40.0 + rand.NormFloat64()*cfg.JitterMs
				if delayMs < 0 {
					delayMs = 0
				}
				d := time.Duration(delayMs * float64(time.Millisecond))
				go func(b []byte, wait time.Duration) {
					time.Sleep(wait)
					_, _ = conn.Write(b)
				}(cp, d)
			} else if _, err := conn.Write(pkt); err != nil {
				close(stopRead)
				return SendStats{}, err
			}
			totalBytesSent += uint64(len(pkt))
			pn := uint64(len(pkts))
			pkts = append(pkts, sentPkt{
				chunk:  c,
				sentAt: time.Now(),
				retx:   isRetx,
			})
			outstanding = append(outstanding, pn)

			if cfg.Pacing {
				var interval time.Duration
				if hasRTT {
					gain := 1.15
					if cwnd < ssthresh {
						gain = 2.0
					}
					interval = time.Duration(float64(srtt) / (gain * cwnd))
				} else {
					interval = 400 * time.Microsecond
				}
				if interval < 50*time.Microsecond {
					interval = 50 * time.Microsecond
				}
				floor := now.Add(-paceBurstLead)
				if nextPace.Before(floor) {
					nextPace = floor
				}
				nextPace = nextPace.Add(interval)
			}
		}

		if nAcked >= totalChunks {
			printProgress("Sending", totalChunks, totalChunks, fileSize, time.Since(startTime), true)
			break
		}
		if time.Since(lastProgress) >= 120*time.Millisecond {
			printProgress("Sending", nAcked, totalChunks, fileSize, time.Since(startTime), false)
			lastProgress = time.Now()
		}

		// Compute next wakeup deadline (earliest of pacing slot or oldest RTO).
		wait := 10 * time.Millisecond
		now = time.Now()
		if cfg.Pacing && len(outstanding) < winCap && (len(retxQueue) > 0 || nextNewChunk < totalChunks) {
			if d := nextPace.Sub(now); d > 0 && d < wait {
				wait = d
			} else if d <= 0 {
				continue
			}
		}
		if len(outstanding) > 0 {
			oldest := outstanding[0]
			rtoRem := rto - now.Sub(pkts[oldest].sentAt)
			if rtoRem <= 0 {
				continue
			}
			if rtoRem < wait {
				wait = rtoRem
			}
		}

		if timer == nil {
			timer = time.NewTimer(wait)
		} else {
			stopTimer()
			timer.Reset(wait)
		}

		select {
		case pkt := <-ackCh:
			processACK(pkt, time.Now())
		case err := <-errCh:
			close(stopRead)
			return SendStats{}, err
		case <-timer.C:
		}
	}
	stopTimer()

	// 3. Teardown: FIN -> FIN_ACK (read via ackCh so only one goroutine reads conn)
	finPkt := EncodeFIN(connID, uint64(len(pkts)))
	var (
		finOK     bool
		arrivals  uint64
		reordered uint64
	)
	finDeadline := time.Now().Add(maxCtrlWait)
	finDone := false
	for !finDone && time.Now().Before(finDeadline) {
		if _, err := conn.Write(finPkt); err != nil {
			close(stopRead)
			return SendStats{}, fmt.Errorf("fin write failed: %w", err)
		}
		stepTimer := time.NewTimer(ctrlRetry)
	stepLoop:
		for {
			select {
			case pkt := <-ackCh:
				if id, pn, err := DecodeACK(pkt); err == nil && id == connID && pn < uint64(len(pkts)) {
					pkts[pn].recvSeen = true
					continue
				}
				if id, ok, arr, reo, err := DecodeFINACK(pkt); err == nil && id == connID {
					finOK = ok
					arrivals = arr
					reordered = reo
					finDone = true
					break stepLoop
				}
			case err := <-errCh:
				stepTimer.Stop()
				close(stopRead)
				return SendStats{}, fmt.Errorf("fin handshake failed: %w", err)
			case <-stepTimer.C:
				break stepLoop
			}
		}
		stepTimer.Stop()
	}
	close(stopRead)
	if !finDone {
		return SendStats{}, fmt.Errorf("fin handshake failed: control packet timeout")
	}

	// Drain any late ACKs already queued in ackCh so spurious counts are accurate.
drainLate:
	for {
		select {
		case pkt := <-ackCh:
			if id, pn, err := DecodeACK(pkt); err == nil && id == connID && pn < uint64(len(pkts)) {
				pkts[pn].recvSeen = true
			}
		default:
			break drainLate
		}
	}

	if !finOK {
		return SendStats{}, errors.New("receiver reported SHA-256 mismatch")
	}

	elapsed := time.Since(startTime).Seconds()

	// Ground-truth spurious retransmission count matching ruft_pilot.py logic.
	deliveredBefore := make([]bool, totalChunks)
	var retxCount, spuriousCount uint64
	for _, p := range pkts {
		if p.retx {
			retxCount++
			if p.chunk < totalChunks && deliveredBefore[p.chunk] {
				spuriousCount++
			}
		}
		if p.recvSeen && p.chunk < totalChunks {
			deliveredBefore[p.chunk] = true
		}
	}

	reordRate := 0.0
	if arrivals > 0 {
		reordRate = float64(reordered) / float64(arrivals)
	}
	goodput := 0.0
	if elapsed > 0 {
		goodput = float64(fileSize) * 8.0 / elapsed / 1e6
	}

	return SendStats{
		Detector:        cfg.Detector,
		CC:              cfg.CC,
		Bytes:           fileSize,
		BytesSent:       totalBytesSent,
		TotalChunks:     totalChunks,
		Transmissions:   uint64(len(pkts)),
		Retransmissions: retxCount,
		SpuriousRetx:    spuriousCount,
		Arrivals:        arrivals,
		Reordered:       reordered,
		ReorderingRate:  reordRate,
		DurationSeconds: elapsed,
		GoodputMbps:     goodput,
		Completed:       true,
	}, nil
}

func exchangeCtrl(conn *net.UDPConn, pkt []byte, match func([]byte) bool) error {
	deadline := time.Now().Add(maxCtrlWait)
	buf := make([]byte, 2048)
	for time.Now().Before(deadline) {
		if _, err := conn.Write(pkt); err != nil {
			return err
		}
		stepEnd := time.Now().Add(ctrlRetry)
		for time.Now().Before(stepEnd) {
			_ = conn.SetReadDeadline(stepEnd)
			n, err := conn.Read(buf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					break
				}
				return err
			}
			if match(buf[:n]) {
				return nil
			}
		}
	}
	return errors.New("control packet timeout")
}

// Unused import guard
var _ = binary.BigEndian
