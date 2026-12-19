package ruft

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetectorQ95AndWindow(t *testing.T) {
	d := NewLossDetector(DetectorQRW)
	minRTT := 40 * time.Millisecond
	srtt := 50 * time.Millisecond

	if got := d.ReorderingWindow(minRTT, srtt); got != minRTT/4 {
		t.Fatalf("expected warmup window %v, got %v", minRTT/4, got)
	}

	// Add 10 samples; 1.1 * p95 should drive window, clamped to [minRTT/8, srtt].
	for i := 1; i <= 10; i++ {
		d.AddSample(time.Duration(i)*2*time.Millisecond, false)
	}
	wnd := d.ReorderingWindow(minRTT, srtt)
	if wnd < minRTT/8 || wnd > srtt {
		t.Fatalf("window %v outside bounds [%v, %v]", wnd, minRTT/8, srtt)
	}

	// Wrongly declared loss adds 25% inflation.
	d2 := NewLossDetector(DetectorQRW)
	d2.AddSample(20*time.Millisecond, true)
	if d2.samples[0] != 25*time.Millisecond {
		t.Fatalf("expected 25ms after 1.25x feedback, got %v", d2.samples[0])
	}
}

func TestEndToEndEdgeSizes(t *testing.T) {
	sizes := []int{0, 1, 1199, 1200, 1201, 250000}
	for _, sz := range sizes {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		srcFile := filepath.Join(srcDir, "payload.bin")

		buf := make([]byte, sz)
		if sz > 0 {
			if _, err := rand.Read(buf); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(srcFile, buf, 0o644); err != nil {
			t.Fatal(err)
		}
		wantHash := sha256.Sum256(buf)

		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := pc.LocalAddr().String()
		_ = pc.Close()

		recvErr := make(chan error, 1)
		go func() {
			_, err := RecvFile(RecvConfig{Listen: addr, OutDir: dstDir})
			recvErr <- err
		}()

		time.Sleep(30 * time.Millisecond)
		stats, err := SendFile(SendConfig{
			To:       addr,
			FilePath: srcFile,
			Detector: DetectorQRW,
			CC:       "aimd",
			Pacing:   true,
		})
		if err != nil {
			t.Fatalf("size=%d send failed: %v", sz, err)
		}
		if !stats.Completed || stats.Bytes != uint64(sz) {
			t.Fatalf("size=%d bad stats: %+v", sz, stats)
		}
		if err := <-recvErr; err != nil {
			t.Fatalf("size=%d recv failed: %v", sz, err)
		}

		gotBytes, err := os.ReadFile(filepath.Join(dstDir, "payload.bin"))
		if err != nil {
			t.Fatalf("size=%d read out: %v", sz, err)
		}
		if !bytes.Equal(gotBytes, buf) || sha256.Sum256(gotBytes) != wantHash {
			t.Fatalf("size=%d content mismatch", sz)
		}
		if _, err := os.Stat(filepath.Join(dstDir, "payload.bin.part")); !os.IsNotExist(err) {
			t.Fatalf("size=%d leftover .part file", sz)
		}
	}
}

func TestReorderProxyPTvsQRW(t *testing.T) {
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "test.bin")
	buf := make([]byte, 200*1200)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFile, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	runWithProxy := func(det DetectorKind) SendStats {
		dstDir := t.TempDir()
		recvPC, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		recvAddr := recvPC.LocalAddr().String()
		_ = recvPC.Close()

		recvErr := make(chan error, 1)
		go func() {
			_, err := RecvFile(RecvConfig{Listen: recvAddr, OutDir: dstDir})
			recvErr <- err
		}()
		time.Sleep(30 * time.Millisecond)

		proxyConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer proxyConn.Close()
		rUDPAddr, _ := net.ResolveUDPAddr("udp", recvAddr)

		var senderAddr atomic.Pointer[net.UDPAddr]
		var seq atomic.Uint64
		stop := make(chan struct{})
		defer close(stop)

		go func() {
			b := make([]byte, 4096)
			for {
				_ = proxyConn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
				n, from, err := proxyConn.ReadFromUDP(b)
				if err != nil {
					select {
					case <-stop:
						return
					default:
						continue
					}
				}
				pkt := make([]byte, n)
				copy(pkt, b[:n])
				if from.Port == rUDPAddr.Port {
					if sa := senderAddr.Load(); sa != nil {
						go func(p []byte, dst *net.UDPAddr) {
							time.Sleep(5 * time.Millisecond)
							_, _ = proxyConn.WriteToUDP(p, dst)
						}(pkt, sa)
					}
				} else {
					senderAddr.Store(from)
					idx := seq.Add(1)
					// Deterministically delay every 4th packet by 25ms (others 5ms) to induce reordering.
					delay := 5 * time.Millisecond
					if pkt[0] == PktDATA && idx%4 == 0 {
						delay = 28 * time.Millisecond
					}
					go func(p []byte, d time.Duration) {
						time.Sleep(d)
						_, _ = proxyConn.WriteToUDP(p, rUDPAddr)
					}(pkt, delay)
				}
			}
		}()

		stats, err := SendFile(SendConfig{
			To:       proxyConn.LocalAddr().String(),
			FilePath: srcFile,
			Detector: det,
			CC:       "aimd",
			Pacing:   true,
		})
		if err != nil {
			t.Fatalf("%s send err: %v", det, err)
		}
		if err := <-recvErr; err != nil {
			t.Fatalf("%s recv err: %v", det, err)
		}
		return stats
	}

	pt := runWithProxy(DetectorPT)
	qrw := runWithProxy(DetectorQRW)
	t.Logf("PT:  tx=%d retx=%d spurious=%d time=%.3fs", pt.Transmissions, pt.Retransmissions, pt.SpuriousRetx, pt.DurationSeconds)
	t.Logf("QRW: tx=%d retx=%d spurious=%d time=%.3fs", qrw.Transmissions, qrw.Retransmissions, qrw.SpuriousRetx, qrw.DurationSeconds)

	if qrw.SpuriousRetx >= pt.SpuriousRetx {
		t.Fatalf("expected QRW spurious (%d) < PT spurious (%d)", qrw.SpuriousRetx, pt.SpuriousRetx)
	}
}
