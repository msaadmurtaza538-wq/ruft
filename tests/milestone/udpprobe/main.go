// udpprobe: path and timer probe for RUFT testbed validation (milestone M3).
//
// The sender emits N numbered 1,200-byte UDP packets on a fixed schedule and
// measures timer error (how late each send fires versus its scheduled time).
// The receiver measures loss, one-way delay (sender and receiver share the
// host clock, since network namespaces share it), jitter and reordering.
//
//	udpprobe recv -listen 10.0.3.2:9100 -n 1000
//	udpprobe send -to 10.0.3.2:9100 -n 1000 -interval 10ms
//
// Both print one JSON line with their statistics.
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"os"
	"sort"
	"time"
)

const pktSize = 1200

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "send":
		send(os.Args[2:])
	case "recv":
		recv(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: udpprobe send -to HOST:PORT -n N -interval 10ms | udpprobe recv -listen HOST:PORT -n N")
	os.Exit(2)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "udpprobe:", err)
	os.Exit(1)
}

func send(args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "receiver HOST:PORT")
	n := fs.Int("n", 1000, "packets to send")
	interval := fs.Duration("interval", 10*time.Millisecond, "send interval")
	fs.Parse(args)
	if *to == "" {
		usage()
	}
	conn, err := net.Dial("udp", *to)
	if err != nil {
		die(err)
	}
	defer conn.Close()

	buf := make([]byte, pktSize)
	lateUs := make([]float64, 0, *n)
	start := time.Now()
	for i := 0; i < *n; i++ {
		target := start.Add(time.Duration(i) * *interval)
		if d := time.Until(target); d > 0 {
			time.Sleep(d)
		}
		now := time.Now()
		lateUs = append(lateUs, float64(now.Sub(target).Microseconds()))
		binary.BigEndian.PutUint64(buf[0:8], uint64(i))
		binary.BigEndian.PutUint64(buf[8:16], uint64(now.UnixNano()))
		if _, err := conn.Write(buf); err != nil {
			die(err)
		}
	}
	// Timer error excludes packet 0, which is sent immediately by design.
	te := lateUs
	if len(te) > 1 {
		te = te[1:]
	}
	out := map[string]any{
		"sent":              *n,
		"interval_ms":       float64(interval.Microseconds()) / 1000,
		"timer_err_p50_us":  pct(te, 50),
		"timer_err_p99_us":  pct(te, 99),
		"timer_err_max_us":  pct(te, 100),
		"timer_err_mean_us": round(mean(te), 1),
	}
	json.NewEncoder(os.Stdout).Encode(out)
}

func recv(args []string) {
	fs := flag.NewFlagSet("recv", flag.ExitOnError)
	listen := fs.String("listen", "", "HOST:PORT to listen on")
	n := fs.Int("n", 1000, "packets the sender will send")
	idle := fs.Duration("idle", 2*time.Second, "stop after this long without packets")
	wait := fs.Duration("wait", 30*time.Second, "give up if no packet arrives within this time")
	fs.Parse(args)
	if *listen == "" {
		usage()
	}
	addr, err := net.ResolveUDPAddr("udp", *listen)
	if err != nil {
		die(err)
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		die(err)
	}
	defer conn.Close()
	conn.SetReadBuffer(4 << 20)

	buf := make([]byte, 2048)
	var order []uint64
	seen := map[uint64]bool{}
	dups := 0
	var owdMs []float64
	deadline := *wait
	for {
		conn.SetReadDeadline(time.Now().Add(deadline))
		k, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			break // timeout: idle period passed
		}
		now := time.Now().UnixNano()
		if k < 16 {
			continue
		}
		deadline = *idle
		seq := binary.BigEndian.Uint64(buf[0:8])
		sent := int64(binary.BigEndian.Uint64(buf[8:16]))
		if seen[seq] {
			dups++
			continue
		}
		seen[seq] = true
		order = append(order, seq)
		owdMs = append(owdMs, float64(now-sent)/1e6)
	}

	got := len(order)
	overtaken, overtaking := reorderStats(order)
	out := map[string]any{
		"expected":       *n,
		"received":       got,
		"duplicates":     dups,
		"loss_pct":       round(100*float64(*n-got)/float64(*n), 2),
		"owd_median_ms":  round(pct(owdMs, 50), 3),
		"owd_mean_ms":    round(mean(owdMs), 3),
		"owd_std_ms":     round(std(owdMs), 3),
		"owd_p5_ms":      round(pct(owdMs, 5), 3),
		"owd_p95_ms":     round(pct(owdMs, 95), 3),
		"overtaken_pct":  round(ratio(overtaken, got), 2),
		"overtaking_pct": round(ratio(overtaking, got), 2),
	}
	json.NewEncoder(os.Stdout).Encode(out)
}

// reorderStats returns, for an arrival order of distinct sequence numbers:
//   - overtaken: packets that arrive after a higher-numbered packet
//     (the proposal's "share of packets overtaken by a later one");
//   - overtaking: packets that arrive while a lower-numbered packet that will
//     still arrive is missing (what netem's "reorder P%" configures).
func reorderStats(order []uint64) (overtaken, overtaking int) {
	var maxSeen uint64
	first := true
	for _, s := range order {
		if !first && s < maxSeen {
			overtaken++
		}
		if first || s > maxSeen {
			maxSeen = s
		}
		first = false
	}
	sorted := append([]uint64(nil), order...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	arrived := map[uint64]bool{}
	ptr := 0
	for _, s := range order {
		if s > sorted[ptr] {
			overtaking++
		}
		arrived[s] = true
		for ptr < len(sorted) && arrived[sorted[ptr]] {
			ptr++
		}
	}
	return
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func mean(x []float64) float64 {
	if len(x) == 0 {
		return math.NaN()
	}
	s := 0.0
	for _, v := range x {
		s += v
	}
	return s / float64(len(x))
}

func std(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := mean(x)
	s := 0.0
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return math.Sqrt(s / float64(len(x)))
}

func pct(x []float64, p float64) float64 {
	if len(x) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), x...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i]
}

func round(v float64, d int) float64 {
	if math.IsNaN(v) {
		return v
	}
	f := math.Pow(10, float64(d))
	return math.Round(v*f) / f
}
