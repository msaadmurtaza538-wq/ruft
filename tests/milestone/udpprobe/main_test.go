package main

import "testing"

func TestReorderStats(t *testing.T) {
	cases := []struct {
		order                 []uint64
		overtaken, overtaking int
	}{
		{[]uint64{0, 1, 2, 3, 4}, 0, 0},
		// Packet 4 skips the delay line and overtakes 1, 2, 3.
		{[]uint64{0, 4, 1, 2, 3, 5}, 3, 1},
		// Swap of neighbours: 2 overtakes 1.
		{[]uint64{0, 2, 1, 3}, 1, 1},
		// Packet 2 lost: 3 arriving after 1 is not reordering.
		{[]uint64{0, 1, 3, 4}, 0, 0},
	}
	for _, c := range cases {
		a, b := reorderStats(c.order)
		if a != c.overtaken || b != c.overtaking {
			t.Errorf("%v: got overtaken=%d overtaking=%d, want %d %d", c.order, a, b, c.overtaken, c.overtaking)
		}
	}
}
