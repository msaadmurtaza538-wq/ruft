// Package e2e runs complete RUFT transfers over loopback, directly and
// through the user-space impairment relay, and checks the received file.
package e2e

import (
	"bytes"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/impair"
	"github.com/msaadmurtaza538-wq/ruft/internal/receiver"
	"github.com/msaadmurtaza538-wq/ruft/internal/sender"
)

type run struct {
	send   sender.Result
	code   int
	recv   receiver.Result
	recvEr error
}

func transfer(t *testing.T, size int, det string, path *impair.Config) run {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "file.bin")
	os.MkdirAll(filepath.Dir(src), 0o755)
	data := make([]byte, size)
	rand.Read(data)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")

	rc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	target := rc.LocalAddr().(*net.UDPAddr)
	to := target.String()
	if path != nil {
		pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		relay, err := impair.Start(pc, target, *path)
		if err != nil {
			t.Fatal(err)
		}
		defer relay.Close()
		to = pc.LocalAddr().String()
	}

	var r run
	done := make(chan struct{})
	go func() {
		r.recv, r.recvEr = receiver.Run(receiver.Config{Conn: rc, OutDir: out, Linger: 300 * time.Millisecond, IdleTimeout: 10 * time.Second})
		close(done)
	}()
	r.send, r.code = sender.Run(sender.Config{To: to, File: src, Detector: det})
	<-done
	rc.Close()

	got, err := os.ReadFile(filepath.Join(out, "file.bin"))
	if r.code != 0 || r.recvEr != nil || err != nil || !bytes.Equal(got, data) {
		t.Fatalf("size %d det %s: code=%d recvErr=%v readErr=%v equal=%v\n%v\n%v",
			size, det, r.code, r.recvEr, err, bytes.Equal(got, data), r.send, r.recv)
	}
	if _, err := os.Stat(filepath.Join(out, "file.bin.part")); err == nil {
		t.Fatal(".part file left behind")
	}
	return r
}

// E0-style edge sizes around the 1,200-byte chunk boundary, on a clean path.
func TestEdgeSizesClean(t *testing.T) {
	for _, size := range []int{0, 1, 1199, 1200, 1201, 1<<20 + 17} {
		for _, det := range []string{"pt", "qrw"} {
			r := transfer(t, size, det, nil)
			if r.recv.SpuriousRx != 0 {
				t.Errorf("size %d %s: %d spurious retransmissions on a clean path", size, det, r.recv.SpuriousRx)
			}
		}
	}
}

func TestLossyPath(t *testing.T) {
	for _, det := range []string{"pt", "qrw"} {
		r := transfer(t, 2<<20, det, &impair.Config{FwdDelay: 20 * time.Millisecond, RevDelay: 5 * time.Millisecond, FwdLoss: 0.05, RevLoss: 0.02, Seed: 7})
		if r.send.Retx == 0 {
			t.Errorf("%s: no retransmissions at 5%% loss", det)
		}
		t.Logf("%s 5%% loss: %v", det, r.send)
	}
}

// The core claim on a small scale: under jitter that reorders packets, C1
// should make far fewer spurious retransmissions than the packet threshold.
func TestJitterC1VersusPT(t *testing.T) {
	path := impair.Config{FwdDelay: 40 * time.Millisecond, FwdJitter: 15 * time.Millisecond, RevDelay: 10 * time.Millisecond, FwdLoss: 0.005, Seed: 3}
	pt := transfer(t, 600*1200, "pt", &path)
	qrw := transfer(t, 600*1200, "qrw", &path)
	t.Logf("PT : %v\n     %v", pt.send, pt.recv)
	t.Logf("QRW: %v\n     %v", qrw.send, qrw.recv)
	if !(qrw.recv.SpuriousRx < pt.recv.SpuriousRx) {
		t.Errorf("C1 spurious %d not below PT %d", qrw.recv.SpuriousRx, pt.recv.SpuriousRx)
	}
}
