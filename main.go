// gpuwho shows which processes are using the GPU, per engine, on Linux.
//
// It reads the per-client usage counters that DRM drivers publish in
// /proc/<pid>/fdinfo (i915, xe, amdgpu, msm, panfrost, panthor, v3d, ...),
// samples them twice and reports the difference.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/sudarshanmg/gpuwho/internal/drm"
	"github.com/sudarshanmg/gpuwho/internal/ui"
)

// version is set by release builds (-ldflags "-X main.version=...").
// `go install ...@vX.Y.Z` doesn't set it, so fall back to the module
// version Go records in the binary.
var version = "dev"

func versionString() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return version
}

func main() {
	var (
		interval = flag.Duration("i", time.Second, "sampling `interval`")
		count    = flag.Int("n", 0, "number of updates, then exit (0: until Ctrl+C)")
		once     = flag.Bool("once", false, "sample once and print a table (no live view)")
		asJSON   = flag.Bool("json", false, "print one JSON object per sample")
		active   = flag.Bool("active", false, "only show processes that used the GPU in the interval")
		pids     = flag.String("p", "", "only these PIDs (comma-separated)")
		procRoot = flag.String("proc", "/proc", "procfs `path` (for testing)")
		noColor  = flag.Bool("no-color", false, "disable colour")
		showVer  = flag.Bool("version", false, "print the version")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "gpuwho: which processes are using the GPU.\n\nUsage: gpuwho [flags]\n\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n  gpuwho              live view, refreshed every second\n  gpuwho --once       one table, then exit\n  gpuwho --json -n 5  five JSON samples\n  sudo gpuwho         include other users' processes\n")
	}
	flag.Parse()
	if *showVer {
		fmt.Println("gpuwho", versionString())
		return
	}
	if *interval < 50*time.Millisecond {
		fmt.Fprintln(os.Stderr, "gpuwho: interval must be at least 50ms")
		os.Exit(2)
	}

	pidSet := map[int]bool{}
	for _, s := range strings.Split(*pids, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gpuwho: bad pid %q\n", s)
			os.Exit(2)
		}
		pidSet[n] = true
	}

	tty := isTTY(os.Stdout)
	live := tty && !*once && !*asJSON
	if *once || (!tty && !*asJSON && *count == 0) {
		*count = 1
	}
	color := tty && !*noColor && os.Getenv("NO_COLOR") == ""

	prev, err := drm.Scan(*procRoot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gpuwho:", err)
		os.Exit(1)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	if live {
		fmt.Print("\x1b[?1049h\x1b[?25l") // alternate screen, hide cursor
		defer fmt.Print("\x1b[?25h\x1b[?1049l")
	}

	tick := time.NewTicker(*interval)
	defer tick.Stop()
	for n := 0; *count == 0 || n < *count; n++ {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		cur, err := drm.Scan(*procRoot)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gpuwho:", err)
			return
		}
		rows, devs := drm.Diff(prev, cur)
		prev = cur

		kept := rows[:0]
		for _, r := range rows {
			if len(pidSet) > 0 && !pidSet[r.PID] {
				continue
			}
			if *active && r.Busiest < 0.05 {
				continue
			}
			kept = append(kept, r)
		}

		if *asJSON {
			if err := ui.JSON(os.Stdout, cur.At, kept, devs, cur.Hidden); err != nil {
				return
			}
			continue
		}
		cols, lines := termSize()
		opts := ui.Options{Color: color, Width: cols, Interval: *interval, Hidden: cur.Hidden}
		if live {
			// leave room for each device's header and engine bars
			used := 4
			for _, d := range devs {
				used += len(d.Engines) + 2
			}
			opts.Limit = max(3, lines-used)
			var buf bytes.Buffer
			buf.WriteString("\x1b[H\x1b[2J")
			ui.Table(&buf, kept, devs, opts)
			buf.WriteString("\n\x1b[2mCtrl+C to quit\x1b[0m")
			os.Stdout.Write(buf.Bytes())
		} else {
			ui.Table(os.Stdout, kept, devs, opts)
		}
	}
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// termSize returns the terminal's columns and lines (100x40 if unknown).
func termSize() (int, int) {
	var ws struct{ Row, Col, X, Y uint16 }
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&ws)))
	if e != 0 || ws.Col == 0 {
		return 100, 40
	}
	return int(ws.Col), int(ws.Row)
}
