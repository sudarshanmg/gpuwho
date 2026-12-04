// Package ui renders gpuwho's samples as a terminal table or JSON.
package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/sudarshanmg/gpuwho/internal/drm"
)

// Options shape one rendering.
type Options struct {
	Color    bool
	Width    int           // terminal columns; 0 means 100
	Interval time.Duration // shown in the header
	Hidden   int           // processes we could not read
	Limit    int           // max process rows; 0 means all
}

const (
	reset = "\x1b[0m"
	dim   = "\x1b[2m"
	bold  = "\x1b[1m"
)

// barColor runs cool to warm with load: ice blue, white, warm orange.
func barColor(pct float64) string {
	switch {
	case pct >= 70:
		return "\x1b[38;2;255;179;122m"
	case pct >= 30:
		return "\x1b[38;2;237;237;234m"
	default:
		return "\x1b[38;2;126;162;255m"
	}
}

type painter struct{ on bool }

func (p painter) c(code, s string) string {
	if !p.on {
		return s
	}
	return code + s + reset
}

// Table writes the device summary and the process table.
func Table(w io.Writer, rows []drm.Row, devs []drm.Device, o Options) {
	p := painter{o.Color}
	width := o.Width
	if width <= 0 {
		width = 100
	}

	if len(devs) == 0 {
		fmt.Fprintln(w, p.c(dim, "No GPU clients found. Is anything using the GPU, and is this a DRM driver that reports usage?"))
		hidden(w, p, o)
		return
	}

	for _, d := range devs {
		title := fmt.Sprintf("%s  %s", d.Driver, d.PDev)
		right := ""
		if o.Interval > 0 {
			right = fmt.Sprintf("every %s", o.Interval)
		}
		pad := width - len(title) - len(right) - 1
		if pad < 1 {
			pad = 1
		}
		fmt.Fprintln(w, p.c(bold, title)+strings.Repeat(" ", pad)+p.c(dim, right))

		nameW := 0
		for _, e := range d.Engines {
			nameW = max(nameW, len(e.Name))
		}
		barW := min(40, max(10, width-nameW-12))
		for _, e := range d.Engines {
			fill := int(math.Round(e.Percent / 100 * float64(barW)))
			bar := p.c(barColor(e.Percent), strings.Repeat("█", fill)) + p.c(dim, strings.Repeat("░", barW-fill))
			fmt.Fprintf(w, "  %-*s  %s %5.1f%%\n", nameW, e.Name, bar, e.Percent)
		}
		fmt.Fprintln(w)
	}

	// One column per engine seen on any device, in a stable order.
	var engines []string
	seen := map[string]bool{}
	for _, d := range devs {
		for _, e := range d.Engines {
			if !seen[e.Name] {
				seen[e.Name] = true
				engines = append(engines, e.Name)
			}
		}
	}
	multiDev := len(devs) > 1

	head := fmt.Sprintf("%7s  %-16s %6s", "PID", "PROCESS", "GPU")
	for _, e := range engines {
		head += fmt.Sprintf(" %*s", colW(e), e)
	}
	head += fmt.Sprintf(" %8s", "MEM")
	if multiDev {
		head += "  DEVICE"
	}
	fmt.Fprintln(w, p.c(dim, head))

	shown := rows
	if o.Limit > 0 && len(shown) > o.Limit {
		shown = shown[:o.Limit]
	}
	for _, r := range shown {
		per := map[string]float64{}
		for _, e := range r.Engines {
			per[e.Name] = e.Percent
		}
		name := r.Name
		if len(name) > 16 {
			name = name[:16]
		}
		line := fmt.Sprintf("%7d  %-16s ", r.PID, name)
		gpu := fmt.Sprintf("%5.1f%%", r.Busiest)
		if r.Busiest >= 0.05 {
			gpu = p.c(barColor(r.Busiest), gpu)
		} else {
			gpu = p.c(dim, gpu)
		}
		line += gpu
		for _, e := range engines {
			v, ok := per[e]
			cell := "-"
			if ok {
				cell = fmt.Sprintf("%.1f%%", v)
			}
			if !ok || v < 0.05 {
				line += " " + p.c(dim, fmt.Sprintf("%*s", colW(e), cell))
			} else {
				line += fmt.Sprintf(" %*s", colW(e), cell)
			}
		}
		line += fmt.Sprintf(" %8s", human(r.Resident))
		if multiDev {
			line += "  " + p.c(dim, r.PDev)
		}
		fmt.Fprintln(w, line)
	}
	if len(shown) < len(rows) {
		fmt.Fprintln(w, p.c(dim, fmt.Sprintf("%7s  … %d more", "", len(rows)-len(shown))))
	}
	hidden(w, p, o)
}

func hidden(w io.Writer, p painter, o Options) {
	if o.Hidden > 0 {
		fmt.Fprintln(w, p.c(dim, fmt.Sprintf("\n%d user processes could not be read; run with sudo to include them.", o.Hidden)))
	}
}

func colW(engine string) int { return max(7, len(engine)) }

func human(b uint64) string {
	if b == 0 {
		return "-"
	}
	const unit = 1024
	units := []string{"B", "K", "M", "G", "T"}
	f := float64(b)
	i := 0
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	if f >= 100 || i == 0 {
		return fmt.Sprintf("%.0f%s", f, units[i])
	}
	return fmt.Sprintf("%.1f%s", f, units[i])
}

// JSON writes one sample as a single line of JSON.
func JSON(w io.Writer, at time.Time, rows []drm.Row, devs []drm.Device, hiddenProcs int) error {
	type eng struct {
		Name    string  `json:"name"`
		Percent float64 `json:"percent"`
	}
	type dev struct {
		Driver  string `json:"driver"`
		PDev    string `json:"pdev"`
		Engines []eng  `json:"engines"`
	}
	type proc struct {
		PID      int     `json:"pid"`
		Name     string  `json:"name"`
		Cmdline  string  `json:"cmdline"`
		Driver   string  `json:"driver"`
		PDev     string  `json:"pdev"`
		Percent  float64 `json:"percent"`
		Engines  []eng   `json:"engines"`
		Resident uint64  `json:"resident_bytes"`
		Total    uint64  `json:"total_bytes"`
	}
	conv := func(in []drm.EngineUsage) []eng {
		out := make([]eng, len(in))
		for i, e := range in {
			out[i] = eng{e.Name, round2(e.Percent)}
		}
		return out
	}
	doc := struct {
		Time      time.Time `json:"time"`
		Devices   []dev     `json:"devices"`
		Processes []proc    `json:"processes"`
		Hidden    int       `json:"hidden_processes"`
	}{Time: at, Hidden: hiddenProcs, Devices: []dev{}, Processes: []proc{}}
	for _, d := range devs {
		doc.Devices = append(doc.Devices, dev{d.Driver, d.PDev, conv(d.Engines)})
	}
	for _, r := range rows {
		doc.Processes = append(doc.Processes, proc{r.PID, r.Name, r.Cmdline, r.Driver, r.PDev,
			round2(r.Busiest), conv(r.Engines), r.Resident, r.Total})
	}
	return json.NewEncoder(w).Encode(doc)
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }
