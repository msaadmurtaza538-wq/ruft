package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/msaadmurtaza538-wq/ruft/internal/ruft"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "send":
		cmdSend(os.Args[2:])
	case "recv":
		cmdRecv(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: ruft send --to HOST:PORT [--detector qrw|pt] [--cc aimd|fixed] [--metrics-csv PATH] FILE")
	fmt.Fprintln(os.Stderr, "       ruft recv --listen HOST:PORT --out DIR")
	os.Exit(2)
}

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "ruft: "+format+"\n", a...)
	os.Exit(1)
}

func cmdSend(args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	to := fs.String("to", "", "receiver address HOST:PORT")
	det := fs.String("detector", "qrw", "loss detector: qrw (C1) or pt (baseline)")
	cc := fs.String("cc", "aimd", "congestion control: aimd or fixed")
	chunk := fs.Int("chunk", ruft.DefaultChunkSize, "payload chunk size in bytes")
	initCwnd := fs.Int("init-cwnd", 10, "initial congestion window in packets")
	maxCwnd := fs.Int("max-cwnd", 512, "max congestion window in packets")
	pacing := fs.Bool("pacing", true, "enable packet pacing")
	jitterMs := fs.Float64("jitter-ms", 0, "optional emulated normal jitter std-dev in ms (for two-laptop demos)")
	metricsCSV := fs.String("metrics-csv", "", "optional CSV path to append transfer metrics")
	profile := fs.String("profile", "", "optional testbed profile label for metrics CSV")
	rep := fs.Int("rep", 0, "optional repetition number for metrics CSV")
	_ = fs.Parse(args)

	if *to == "" || fs.NArg() != 1 {
		usage()
	}
	detKind, ok := ruft.ParseDetector(*det)
	if !ok {
		die("unknown detector %q (use qrw or pt)", *det)
	}

	stats, err := ruft.SendFile(ruft.SendConfig{
		To:         *to,
		FilePath:   fs.Arg(0),
		Detector:   detKind,
		ChunkSize:  *chunk,
		CC:         *cc,
		InitCwnd:   *initCwnd,
		MaxCwnd:    *maxCwnd,
		Pacing:     *pacing,
		JitterMs:   *jitterMs,
		MetricsCSV: *metricsCSV,
	})
	if err != nil {
		die("%v", err)
	}

	if *metricsCSV != "" {
		if err := appendMetricsCSV(*metricsCSV, *profile, *rep, stats); err != nil {
			die("write metrics csv: %v", err)
		}
	}

	fmt.Printf("detector=%s cc=%s file_bytes=%d total_bytes_sent=%d total_packets=%d retransmitted=%d spurious_retransmitted=%d seconds=%.4f goodput_mbps=%.3f reorder_rate=%.4f\n",
		stats.Detector, stats.CC, stats.Bytes, stats.BytesSent,
		stats.Transmissions, stats.Retransmissions, stats.SpuriousRetx,
		stats.DurationSeconds, stats.GoodputMbps, stats.ReorderingRate)
}

func cmdRecv(args []string) {
	fs := flag.NewFlagSet("recv", flag.ExitOnError)
	listen := fs.String("listen", "", "address to listen on HOST:PORT")
	out := fs.String("out", "", "output directory")
	_ = fs.Parse(args)

	if *listen == "" || *out == "" {
		usage()
	}
	stats, err := ruft.RecvFile(ruft.RecvConfig{
		Listen: *listen,
		OutDir: *out,
	})
	if err != nil {
		die("%v", err)
	}
	fmt.Printf("out=%s bytes=%d arrivals=%d reordered=%d sha256_ok=%v\n",
		stats.OutPath, stats.Bytes, stats.Arrivals, stats.Reordered, stats.SHA256OK)
}

func appendMetricsCSV(path, profile string, rep int, s ruft.SendStats) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	needHeader := false
	if _, err := os.Stat(path); os.IsNotExist(err) {
		needHeader = true
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	w := csv.NewWriter(f)
	if needHeader {
		if err := w.Write([]string{
			"profile", "detector", "cc", "rep", "bytes", "seconds", "goodput_mbps",
			"transmissions", "retransmissions", "spurious_retransmissions", "arrivals", "reordered", "reordering_rate",
		}); err != nil {
			return err
		}
	}
	err = w.Write([]string{
		profile,
		string(s.Detector),
		s.CC,
		strconv.Itoa(rep),
		strconv.FormatUint(s.Bytes, 10),
		fmt.Sprintf("%.4f", s.DurationSeconds),
		fmt.Sprintf("%.3f", s.GoodputMbps),
		strconv.FormatUint(s.Transmissions, 10),
		strconv.FormatUint(s.Retransmissions, 10),
		strconv.FormatUint(s.SpuriousRetx, 10),
		strconv.FormatUint(s.Arrivals, 10),
		strconv.FormatUint(s.Reordered, 10),
		fmt.Sprintf("%.4f", s.ReorderingRate),
	})
	if err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}
