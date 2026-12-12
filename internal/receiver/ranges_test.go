package receiver

import (
	"math/rand"
	"testing"

	"github.com/msaadmurtaza538-wq/ruft/internal/wire"
)

func TestRangesMerge(t *testing.T) {
	s := newPNRanges()
	for _, pn := range []uint64{1, 2, 3, 7, 5, 6, 10} {
		if !s.Add(pn) {
			t.Fatalf("pn %d reported duplicate", pn)
		}
	}
	if s.Add(6) {
		t.Fatal("duplicate 6 not detected")
	}
	got := s.Top(nil, 32)
	want := []wire.Range{{Lo: 10, Hi: 10}, {Lo: 5, Hi: 7}, {Lo: 1, Hi: 3}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	s.Add(4) // joins {1,3} and {5,7}
	if got = s.Top(nil, 32); len(got) != 2 || got[1] != (wire.Range{Lo: 1, Hi: 7}) {
		t.Fatalf("after 4: %v", got)
	}
}

func TestRangesRandomOrder(t *testing.T) {
	s := newPNRanges()
	s.maxKept = 1 << 20 // keep everything for this test
	perm := rand.New(rand.NewSource(1)).Perm(5000)
	for _, v := range perm {
		s.Add(uint64(v))
	}
	got := s.Top(nil, 32)
	if len(got) != 1 || got[0] != (wire.Range{Lo: 0, Hi: 4999}) {
		t.Fatalf("got %v", got)
	}
}
