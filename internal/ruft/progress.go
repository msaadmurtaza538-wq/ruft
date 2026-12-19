package ruft

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const progressBarWidth = 28

func printProgress(label string, doneChunks, totalChunks uint32, totalBytes uint64, elapsed time.Duration, finished bool) {
	if totalChunks == 0 {
		return
	}
	frac := float64(doneChunks) / float64(totalChunks)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	filled := int(frac * progressBarWidth)
	if filled > progressBarWidth {
		filled = progressBarWidth
	}
	var bar string
	if filled == progressBarWidth {
		bar = strings.Repeat("=", progressBarWidth)
	} else if filled > 0 {
		bar = strings.Repeat("=", filled-1) + ">" + strings.Repeat("-", progressBarWidth-filled)
	} else {
		bar = strings.Repeat("-", progressBarWidth)
	}

	doneBytes := uint64(float64(totalBytes) * frac)
	if doneChunks >= totalChunks {
		doneBytes = totalBytes
	}
	mbps := 0.0
	if secs := elapsed.Seconds(); secs > 0 {
		mbps = float64(doneBytes) * 8.0 / secs / 1e6
	}

	fmt.Fprintf(os.Stderr, "\r%-9s [%s] %5.1f%%  %.2f/%.2f MB  %5.2f Mbit/s",
		label, bar, frac*100.0,
		float64(doneBytes)/(1024*1024), float64(totalBytes)/(1024*1024), mbps)
	if finished {
		fmt.Fprintln(os.Stderr)
	}
}
