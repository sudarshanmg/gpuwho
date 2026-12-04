package drm

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Owner is a process that holds a DRM client.
type Owner struct {
	PID     int
	Name    string // /proc/<pid>/comm
	Cmdline string
}

// Snapshot is every DRM client visible at one moment.
type Snapshot struct {
	At      time.Time
	Clients map[string]*Client // by Client.Key()
	Owners  map[string]Owner   // by Client.Key(): the lowest PID holding it
	Hidden  int                // user processes whose fdinfo we may not read
}

// Scan reads /proc (or root, for tests) and returns a snapshot.
func Scan(root string) (*Snapshot, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	s := &Snapshot{At: time.Now(), Clients: map[string]*Client{}, Owners: map[string]Owner{}}

	for _, ent := range entries {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fdinfo"))
		if err != nil {
			// Count only real programs: kernel threads have no command
			// line and never hold a GPU client.
			if errors.Is(err, fs.ErrPermission) && cmdline(filepath.Join(dir, "cmdline")) != "" {
				s.Hidden++
			}
			continue
		}
		var owner *Owner
		for _, fd := range fds {
			// Only DRM device files carry drm-* lines; reading every fdinfo
			// is cheap, but skip the ones that obviously aren't DRM.
			b, err := os.ReadFile(filepath.Join(dir, "fdinfo", fd.Name()))
			if err != nil || !strings.Contains(string(b), "drm-client-id") {
				continue
			}
			c := Parse(string(b))
			if c == nil {
				continue
			}
			k := c.Key()
			if _, seen := s.Clients[k]; !seen {
				s.Clients[k] = c
			}
			if owner == nil {
				owner = &Owner{PID: pid, Name: readTrim(filepath.Join(dir, "comm")),
					Cmdline: cmdline(filepath.Join(dir, "cmdline"))}
			}
			if o, ok := s.Owners[k]; !ok || pid < o.PID {
				s.Owners[k] = *owner
			}
		}
	}
	return s, nil
}

func readTrim(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func cmdline(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}

// Usage of one engine over an interval, in percent of that engine's
// capacity (0..100).
type EngineUsage struct {
	Name    string
	Percent float64
}

// Row is one process's GPU use on one device over an interval. A process
// holding several clients on the same device is summed into one row.
type Row struct {
	PID      int
	Name     string
	Cmdline  string
	Driver   string
	PDev     string
	Engines  []EngineUsage // sorted by name
	Busiest  float64       // highest engine percent
	Resident uint64        // bytes, summed over regions
	Total    uint64        // bytes, summed over regions
}

// Device is the summed use of every client on one device.
type Device struct {
	Driver  string
	PDev    string
	Engines []EngineUsage
}

// Diff compares two snapshots and returns per-process rows (busiest first)
// and per-device totals. A client that appears only in cur shows 0% for
// this interval: its counters hold its whole lifetime, not this interval.
func Diff(prev, cur *Snapshot) ([]Row, []Device) {
	dt := cur.At.Sub(prev.At)
	if dt <= 0 {
		dt = time.Millisecond
	}
	type rowKey struct {
		pid  int
		pdev string
	}
	rows := map[rowKey]*Row{}
	engSum := map[rowKey]map[string]float64{}
	devs := map[string]*Device{}
	devSum := map[string]map[string]float64{}

	for k, c := range cur.Clients {
		o := cur.Owners[k]
		rk := rowKey{o.PID, c.PDev}
		r := rows[rk]
		if r == nil {
			r = &Row{PID: o.PID, Name: o.Name, Cmdline: o.Cmdline, Driver: c.Driver, PDev: c.PDev}
			rows[rk] = r
			engSum[rk] = map[string]float64{}
		}
		if devs[c.PDev] == nil {
			devs[c.PDev] = &Device{Driver: c.Driver, PDev: c.PDev}
			devSum[c.PDev] = map[string]float64{}
		}
		for _, m := range c.Memory {
			r.Resident += m.Resident
			r.Total += m.Total
		}
		var before *Client
		if prev != nil {
			before = prev.Clients[k]
		}
		for name, e := range c.Engines {
			pct := enginePercent(e, before, name, dt)
			engSum[rk][name] += pct
			devSum[c.PDev][name] += pct
		}
	}

	out := make([]Row, 0, len(rows))
	for rk, r := range rows {
		r.Engines = toUsage(engSum[rk])
		for _, e := range r.Engines {
			if e.Percent > r.Busiest {
				r.Busiest = e.Percent
			}
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Busiest != out[j].Busiest {
			return out[i].Busiest > out[j].Busiest
		}
		if out[i].Resident != out[j].Resident {
			return out[i].Resident > out[j].Resident
		}
		return out[i].PID < out[j].PID
	})

	dl := make([]Device, 0, len(devs))
	for p, d := range devs {
		d.Engines = toUsage(devSum[p])
		dl = append(dl, *d)
	}
	sort.Slice(dl, func(i, j int) bool { return dl[i].PDev < dl[j].PDev })
	return out, dl
}

func enginePercent(e *Engine, before *Client, name string, dt time.Duration) float64 {
	var b *Engine
	if before != nil {
		b = before.Engines[name]
	}
	capacity := float64(e.Capacity)
	if capacity < 1 {
		capacity = 1
	}
	var pct float64
	switch {
	case e.HasCycles && e.TotalCycles > 0:
		var dc, dtot uint64
		if b != nil && e.Cycles >= b.Cycles && e.TotalCycles > b.TotalCycles {
			dc, dtot = e.Cycles-b.Cycles, e.TotalCycles-b.TotalCycles
		}
		if dtot > 0 {
			pct = float64(dc) / float64(dtot) / capacity * 100
		}
	case e.HasNS:
		var d uint64
		if b != nil {
			if e.BusyNS >= b.BusyNS {
				d = e.BusyNS - b.BusyNS
			}
		}
		pct = float64(d) / float64(dt.Nanoseconds()) / capacity * 100
	}
	if pct > 100 {
		pct = 100
	}
	return pct
}

// primary lists each driver's main 3D engine, shown first.
var primary = map[string]int{"render": 0, "gfx": 0, "rcs": 0, "graphics": 0, "fragment": 0, "bin": 1}

func toUsage(m map[string]float64) []EngineUsage {
	u := make([]EngineUsage, 0, len(m))
	for n, p := range m {
		if p > 100 {
			p = 100
		}
		u = append(u, EngineUsage{n, p})
	}
	rank := func(n string) int {
		if r, ok := primary[n]; ok {
			return r
		}
		return 2
	}
	sort.Slice(u, func(i, j int) bool {
		if ri, rj := rank(u[i].Name), rank(u[j].Name); ri != rj {
			return ri < rj
		}
		return u[i].Name < u[j].Name
	})
	return u
}
