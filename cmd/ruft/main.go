// Command ruft sends or receives one file with RUFT, a reliable file-transfer
// protocol over UDP with pluggable loss detection.
//
//	ruft recv --listen 10.0.3.2:9000 --out DIR
//	ruft send --to 10.0.3.2:9000 [--detector pt|qrw] FILE
//
// Each side prints one RESULT line (key=value pairs) to standard output for
// the experiment scripts. Exit codes follow the proposal: 0 on a verified
// transfer; 1 on error; 2 (sender) if all data was acknowledged but FIN-ACK
// never arrived.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/msaadmurtaza538-wq/ruft/internal/receiver"
	"github.com/msaadmurtaza538-wq/ruft/internal/sender"
)

const usage = `usage:
  ruft recv --listen ADDR --out DIR [flags]
  ruft send --to ADDR [--detector pt|qrw] [flags] FILE

detectors:
  pt   packet threshold, the baseline (RUFT-base; RFC 9002 kPacketThreshold = 3)
  qrw  C1 quantile-tracking reordering window (RUFT-M1)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
	switch os.Args[1] {
	case "recv":
		os.Exit(recv(os.Args[2:]))
	case "send":
		os.Exit(send(os.Args[2:]))
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
}

func writeJSON(path string, v any) {
	if path == "" {
		return
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "stats:", err)
	}
}

func recv(args []string) int {
	fs := flag.NewFlagSet("recv", flag.ExitOnError)
	listen := fs.String("listen", ":9000", "UDP address to listen on")
	out := fs.String("out", ".", "output directory")
	wait := fs.Duration("wait", 0, "give up if no SYN arrives within this time (0 = forever)")
	idle := fs.Duration("idle", 30*time.Second, "abort after this long without a valid packet")
	linger := fs.Duration("linger", 2*time.Second, "time to answer repeated FINs after FIN-ACK")
	window := fs.Uint("flow-window", 4096, "flow-control window in chunks")
	stats := fs.String("stats", "", "write the result as JSON to this file")
	verbose := fs.Bool("v", false, "log to stderr")
	fs.Parse(args)

	cfg := receiver.Config{Listen: *listen, OutDir: *out, Wait: *wait, IdleTimeout: *idle, Linger: *linger, FlowWindow: uint32(*window)}
	if *verbose {
		cfg.Logf = receiver.Stdlog("recv ")
	}
	res, err := receiver.Run(cfg)
	fmt.Println(res)
	writeJSON(*stats, res)
	if err != nil {
		fmt.Fprintln(os.Stderr, "recv:", err)
		return 1
	}
	return 0
}

func send(args []string) int {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "receiver UDP address")
	det := fs.String("detector", "pt", "loss detector: pt (baseline) or qrw (C1)")
	window := fs.Int("window", sender.DefaultWindow, "packets in flight")
	stats := fs.String("stats", "", "write the result as JSON to this file")
	trace := fs.String("trace", "", "write a CSV trace of loss events to this file")
	lateRTT := fs.Bool("late-rtt", false, "also sample RTT from late ACKs of packets declared lost (post-hoc variant; off for the official results)")
	verbose := fs.Bool("v", false, "log to stderr")
	fs.Parse(args)
	if *to == "" || fs.NArg() != 1 {
		fmt.Fprint(os.Stderr, usage)
		return 1
	}
	cfg := sender.Config{To: *to, File: fs.Arg(0), Detector: *det, Window: *window, LateRTT: *lateRTT}
	if *verbose {
		cfg.Logf = receiver.Stdlog("send ")
	}
	if *trace != "" {
		f, err := os.Create(*trace)
		if err != nil {
			fmt.Fprintln(os.Stderr, "trace:", err)
			return 1
		}
		defer f.Close()
		fmt.Fprintln(f, "t_us,event,pn,chunk,retx,srtt_ms,reo_wnd_ms")
		cfg.Trace = f
	}
	res, code := sender.Run(cfg)
	fmt.Println(res)
	writeJSON(*stats, res)
	return code
}
