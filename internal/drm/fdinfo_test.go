package drm

import "testing"

// Real output from an i915 (Intel Iris Xe) client.
const i915 = `pos:	0
flags:	02100002
mnt_id:	38
ino:	360
drm-driver:	i915
drm-client-id:	17
drm-pdev:	0000:00:02.0
drm-total-system0:	134740 KiB
drm-shared-system0:	16 MiB
drm-active-system0:	0
drm-resident-system0:	134740 KiB
drm-purgeable-system0:	668 KiB
drm-total-stolen-system0:	0
drm-resident-stolen-system0:	0
drm-engine-render:	35150521328 ns
drm-engine-copy:	0 ns
drm-engine-video:	0 ns
drm-engine-capacity-video:	2
drm-engine-video-enhance:	0 ns
`

// amdgpu, in the format of Documentation/gpu/amdgpu.rst.
const amdgpu = `pos:	0
flags:	02100002
drm-driver:	amdgpu
drm-pdev:	0000:03:00.0
drm-client-id:	42
drm-memory-vram:	1024 KiB
drm-memory-gtt:	512 KiB
drm-engine-gfx:	1000000 ns
drm-engine-compute:	0 ns
drm-engine-enc:	0 ns
`

// xe reports cycles against a running total instead of nanoseconds.
const xe = `drm-driver:	xe
drm-client-id:	7
drm-pdev:	0000:00:02.0
drm-total-system:	2048 KiB
drm-resident-system:	2048 KiB
drm-cycles-rcs:	500
drm-total-cycles-rcs:	1000
drm-cycles-ccs:	0
drm-total-cycles-ccs:	1000
drm-engine-capacity-ccs:	4
`

func TestParseI915(t *testing.T) {
	c := Parse(i915)
	if c == nil {
		t.Fatal("not parsed")
	}
	if c.Driver != "i915" || c.ID != 17 || c.PDev != "0000:00:02.0" {
		t.Fatalf("header: %+v", c)
	}
	if got := c.Engines["render"].BusyNS; got != 35150521328 {
		t.Errorf("render ns = %d", got)
	}
	if got := c.Engines["video"].Capacity; got != 2 {
		t.Errorf("video capacity = %d", got)
	}
	if got := c.Memory["system0"].Resident; got != 134740<<10 {
		t.Errorf("resident = %d", got)
	}
	if len(c.Engines) != 4 {
		t.Errorf("engines = %v", c.Engines)
	}
}

func TestParseAmdgpuLegacyMemory(t *testing.T) {
	c := Parse(amdgpu)
	if c == nil || c.Driver != "amdgpu" {
		t.Fatal("not parsed")
	}
	if c.Memory["vram"].Total != 1024<<10 || c.Memory["gtt"].Total != 512<<10 {
		t.Errorf("memory = %+v %+v", c.Memory["vram"], c.Memory["gtt"])
	}
	if c.Engines["gfx"].BusyNS != 1000000 {
		t.Errorf("gfx = %+v", c.Engines["gfx"])
	}
}

func TestParseXeCycles(t *testing.T) {
	c := Parse(xe)
	if c == nil {
		t.Fatal("not parsed")
	}
	rcs := c.Engines["rcs"]
	if !rcs.HasCycles || rcs.Cycles != 500 || rcs.TotalCycles != 1000 {
		t.Errorf("rcs = %+v", rcs)
	}
	if c.Engines["ccs"].Capacity != 4 {
		t.Errorf("ccs capacity = %d", c.Engines["ccs"].Capacity)
	}
}

func TestParseNotDRM(t *testing.T) {
	if Parse("pos:\t0\nflags:\t02\n") != nil {
		t.Error("non-DRM fdinfo parsed as a client")
	}
}
