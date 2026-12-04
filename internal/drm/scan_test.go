package drm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeProc builds a fake /proc: pid -> (comm, fd -> fdinfo text).
func writeProc(t *testing.T, root string, procs map[string]struct {
	comm string
	fds  map[string]string
}) {
	t.Helper()
	for pid, p := range procs {
		dir := filepath.Join(root, pid, "fdinfo")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(root, pid, "comm"), []byte(p.comm+"\n"), 0o644)
		os.WriteFile(filepath.Join(root, pid, "cmdline"), []byte(p.comm+"\x00--flag\x00"), 0o644)
		for fd, text := range p.fds {
			os.WriteFile(filepath.Join(dir, fd), []byte(text), 0o644)
		}
	}
}

func client(id, renderNS string) string {
	return "drm-driver:\ti915\ndrm-client-id:\t" + id + "\ndrm-pdev:\t0000:00:02.0\n" +
		"drm-resident-system0:\t1024 KiB\ndrm-engine-render:\t" + renderNS + " ns\n" +
		"drm-engine-video:\t0 ns\ndrm-engine-capacity-video:\t2\n"
}

func TestScanDedupesSharedClients(t *testing.T) {
	root := t.TempDir()
	type proc = struct {
		comm string
		fds  map[string]string
	}
	writeProc(t, root, map[string]proc{
		// two fds of one process share client 5; the child shares it too
		"100":  {"app", map[string]string{"3": client("5", "0"), "4": client("5", "0"), "9": "pos:\t0\n"}},
		"200":  {"app-child", map[string]string{"3": client("5", "0")}},
		"300":  {"other", map[string]string{"7": client("6", "0")}},
		"self": {"x", nil}, // non-numeric entries are skipped
	})
	s, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Clients) != 2 {
		t.Fatalf("clients = %d, want 2", len(s.Clients))
	}
	if o := s.Owners["0000:00:02.0/5"]; o.PID != 100 || o.Name != "app" || o.Cmdline != "app --flag" {
		t.Errorf("owner of shared client = %+v, want lowest pid 100", o)
	}
}

func TestDiffPercent(t *testing.T) {
	at := time.Unix(1000, 0)
	mk := func(renderNS, videoNS uint64, at time.Time) *Snapshot {
		c := &Client{Driver: "i915", PDev: "0000:00:02.0", ID: 5,
			Engines: map[string]*Engine{
				"render": {BusyNS: renderNS, Capacity: 1, HasNS: true},
				"video":  {BusyNS: videoNS, Capacity: 2, HasNS: true},
			},
			Memory: map[string]*Memory{"system0": {Resident: 4 << 20}}}
		return &Snapshot{At: at, Clients: map[string]*Client{c.Key(): c},
			Owners: map[string]Owner{c.Key(): {PID: 42, Name: "kitty"}}}
	}
	// over 1 s: render busy 250 ms -> 25%; video 1 s across 2 units -> 50%
	rows, devs := Diff(mk(0, 0, at), mk(250_000_000, 1_000_000_000, at.Add(time.Second)))
	if len(rows) != 1 || len(devs) != 1 {
		t.Fatalf("rows=%d devs=%d", len(rows), len(devs))
	}
	got := map[string]float64{}
	for _, e := range rows[0].Engines {
		got[e.Name] = e.Percent
	}
	if rows[0].Engines[0].Name != "render" {
		t.Errorf("main engine should come first, got %v", rows[0].Engines)
	}
	if !near(got["render"], 25) || !near(got["video"], 50) {
		t.Errorf("engines = %v", got)
	}
	if !near(rows[0].Busiest, 50) || rows[0].Resident != 4<<20 || rows[0].Name != "kitty" {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestDiffCycles(t *testing.T) {
	mk := func(cyc, tot uint64) *Snapshot {
		c := &Client{Driver: "xe", PDev: "p", ID: 1, Memory: map[string]*Memory{},
			Engines: map[string]*Engine{"rcs": {Cycles: cyc, TotalCycles: tot, Capacity: 1, HasCycles: true}}}
		return &Snapshot{At: time.Now(), Clients: map[string]*Client{c.Key(): c}, Owners: map[string]Owner{c.Key(): {PID: 1}}}
	}
	rows, _ := Diff(mk(100, 1000), mk(400, 2000)) // 300 of 1000 cycles
	if !near(rows[0].Busiest, 30) {
		t.Errorf("busiest = %v, want 30", rows[0].Busiest)
	}
}

func TestNewClientIsZero(t *testing.T) {
	c := &Client{PDev: "p", ID: 1, Memory: map[string]*Memory{},
		Engines: map[string]*Engine{"render": {BusyNS: 9e12, Capacity: 1, HasNS: true}}}
	cur := &Snapshot{At: time.Now(), Clients: map[string]*Client{c.Key(): c}, Owners: map[string]Owner{c.Key(): {PID: 1}}}
	prev := &Snapshot{At: cur.At.Add(-time.Second), Clients: map[string]*Client{}, Owners: map[string]Owner{}}
	rows, _ := Diff(prev, cur)
	if rows[0].Busiest != 0 {
		t.Errorf("a client new this interval showed %v%%", rows[0].Busiest)
	}
}

func near(a, b float64) bool { d := a - b; return d < 0.01 && d > -0.01 }
