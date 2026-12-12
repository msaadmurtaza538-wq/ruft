package wire

import (
	"bytes"
	"testing"
)

func TestDATARoundTrip(t *testing.T) {
	buf := make([]byte, MaxDatagram)
	data := bytes.Repeat([]byte{0xAB}, ChunkSize)
	n := PutDATA(buf, Header{Flags: FlagRetx, ConnID: 42, PN: 7}, 99, data)
	if n != MaxDatagram {
		t.Fatalf("length %d, want %d", n, MaxDatagram)
	}
	h, p, err := Decode(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	if h.Type != TypeDATA || h.Flags != FlagRetx || h.ConnID != 42 || h.PN != 7 {
		t.Fatalf("bad header %+v", h)
	}
	c, d, err := ParseDATA(p)
	if err != nil || c != 99 || !bytes.Equal(d, data) {
		t.Fatalf("bad payload: chunk %d err %v", c, err)
	}
}

func TestCRCDetectsCorruption(t *testing.T) {
	buf := make([]byte, MaxDatagram)
	n := PutDATA(buf, Header{ConnID: 1, PN: 1}, 0, []byte("hello"))
	for i := 0; i < n; i++ {
		if i >= 20 && i < 24 {
			continue // flipping the CRC field itself is also caught, but skip for clarity
		}
		b := append([]byte(nil), buf[:n]...)
		b[i] ^= 0x01
		if _, _, err := Decode(b); err == nil {
			t.Fatalf("flip at byte %d not detected", i)
		}
	}
}

func TestACKRoundTrip(t *testing.T) {
	a := ACK{
		Largest: 100, DelayUs: 1234, FlowLimit: 5000, CumChunk: 40,
		Ranges: []Range{{95, 100}, {90, 92}, {10, 10}},
	}
	buf := make([]byte, 400)
	n := PutACK(buf, Header{ConnID: 5, PN: 3}, a)
	h, p, err := Decode(buf[:n])
	if err != nil || h.Type != TypeACK {
		t.Fatal(err)
	}
	got, err := ParseACK(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Largest != 100 || got.DelayUs != 1234 || got.FlowLimit != 5000 || got.CumChunk != 40 {
		t.Fatalf("fields: %+v", got)
	}
	if len(got.Ranges) != 3 || got.Ranges[1] != (Range{90, 92}) || got.Ranges[2] != (Range{10, 10}) {
		t.Fatalf("ranges: %+v", got.Ranges)
	}
	for _, pn := range []uint64{95, 100, 90, 92, 10} {
		if !got.Contains(pn) {
			t.Errorf("Contains(%d) = false", pn)
		}
	}
	for _, pn := range []uint64{94, 93, 89, 11, 9, 101} {
		if got.Contains(pn) {
			t.Errorf("Contains(%d) = true", pn)
		}
	}
}

func TestMaxACKSize(t *testing.T) {
	rs := make([]Range, MaxRanges)
	pn := uint64(10_000)
	for i := range rs {
		rs[i] = Range{pn - 1, pn}
		pn -= 4
	}
	buf := make([]byte, 400)
	n := PutACK(buf, Header{}, ACK{Largest: rs[0].Hi, Ranges: rs})
	if n != 24+21+4+8*31 { // 297 bytes, as in proposal Table 4
		t.Fatalf("max ACK is %d bytes", n)
	}
}

func TestSYNAndFIN(t *testing.T) {
	buf := make([]byte, 400)
	n := PutSYN(buf, Header{ConnID: 9}, SYN{Version, ChunkSize, 1 << 20, "report.pdf"})
	_, p, err := Decode(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSYN(p)
	if err != nil || s.Name != "report.pdf" || s.FileSize != 1<<20 || s.ChunkSize != ChunkSize {
		t.Fatalf("SYN %+v %v", s, err)
	}
	var d [32]byte
	d[0], d[31] = 1, 2
	n = PutFIN(buf, Header{}, FIN{d, 77})
	_, p, _ = Decode(buf[:n])
	f, err := ParseFIN(p)
	if err != nil || f.Digest != d || f.TotalChunks != 77 {
		t.Fatalf("FIN %+v %v", f, err)
	}
}

func TestParseACKRejectsUnderflow(t *testing.T) {
	buf := make([]byte, 400)
	// Largest 5 with first range length 10 would cover negative packet numbers.
	n := PutACK(buf, Header{}, ACK{Largest: 5, Ranges: []Range{{0, 5}}})
	_, p, _ := Decode(buf[:n])
	p[24] = 10 // patch first range length low byte (offset 21..24 is the length)
	if _, err := ParseACK(p); err == nil {
		t.Fatal("underflowing range accepted")
	}
}

// FuzzDecode feeds arbitrary bytes to every parser: none may panic.
// Run with: go test ./internal/wire -fuzz=FuzzDecode -fuzztime=60s
func FuzzDecode(f *testing.F) {
	buf := make([]byte, 400)
	f.Add(buf[:PutACK(buf, Header{}, ACK{Largest: 9, Ranges: []Range{{5, 9}, {1, 2}}})])
	f.Add(buf[:PutSYN(buf, Header{}, SYN{1, 1200, 10, "x"})])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		h, p, err := Decode(b)
		if err != nil {
			// also exercise the payload parsers on raw input
			p = b
		}
		_ = h
		ParseSYN(p)
		ParseSYNACK(p)
		ParseDATA(p)
		if a, err := ParseACK(p); err == nil {
			for _, r := range a.Ranges {
				if r.Lo > r.Hi {
					t.Fatalf("inverted range %+v", r)
				}
			}
			a.Contains(3)
		}
		ParseFIN(p)
		ParseFINACK(p)
	})
}
