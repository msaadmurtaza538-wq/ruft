// Command ruftproxy is a user-space UDP impairment relay for quick checks on
// machines without root. The evaluation uses tc netem (tests/testbed.sh).
//
//	ruftproxy --listen 127.0.0.1:8000 --to 127.0.0.1:9000 --delay 40ms --jitter 15ms --loss 0.005 --rev-delay 10ms
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/impair"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8000", "address the sender sends to")
	to := flag.String("to", "127.0.0.1:9000", "receiver address")
	delay := flag.Duration("delay", 40*time.Millisecond, "forward delay")
	jitter := flag.Duration("jitter", 0, "forward jitter (standard deviation, normal)")
	loss := flag.Float64("loss", 0, "forward loss probability (0..1)")
	skip := flag.Float64("reorder", 0, "probability a packet skips the forward delay (0..1), like netem reorder")
	rev := flag.Duration("rev-delay", 10*time.Millisecond, "reverse delay")
	seed := flag.Int64("seed", 1, "random seed")
	flag.Parse()

	la, err := net.ResolveUDPAddr("udp", *listen)
	check(err)
	ta, err := net.ResolveUDPAddr("udp", *to)
	check(err)
	conn, err := net.ListenUDP("udp", la)
	check(err)
	r, err := impair.Start(conn, ta, impair.Config{FwdDelay: *delay, FwdJitter: *jitter, FwdLoss: *loss, FwdSkip: *skip, RevDelay: *rev, Seed: *seed})
	check(err)
	fmt.Fprintf(os.Stderr, "relaying %v -> %v (delay %v, jitter %v, loss %.3f, reverse %v); Ctrl+C to stop\n", la, ta, *delay, *jitter, *loss, *rev)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	<-sig
	r.Close()
	fmt.Fprintf(os.Stderr, "forward: %d in, %d dropped; reverse: %d in\n", r.Stats.FwdIn.Load(), r.Stats.FwdDropped.Load(), r.Stats.RevIn.Load())
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
