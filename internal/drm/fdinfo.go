// Package drm reads per-client GPU usage from /proc/<pid>/fdinfo, in the
// format the kernel documents as DRM client usage stats
// (Documentation/gpu/drm-usage-stats.rst).
package drm

import (
	"bufio"
	"strconv"
	"strings"
)

// Engine is one engine's counters for one client. Drivers report busy time
// either in nanoseconds (i915, amdgpu, msm, v3d, ...) or as cycles against a
// running total (xe, panthor, ...).
type Engine struct {
	BusyNS      uint64 // drm-engine-<name>: <n> ns
	Cycles      uint64 // drm-cycles-<name>
	TotalCycles uint64 // drm-total-cycles-<name>
	Capacity    uint64 // drm-engine-capacity-<name>; 1 when not reported
	HasNS       bool
	HasCycles   bool
}

// Memory is one memory region's sizes for one client, in bytes.
type Memory struct {
	Total    uint64 // drm-total-<region> (or legacy drm-memory-<region>)
	Resident uint64 // drm-resident-<region>
}

// Client is one DRM file's usage, as read from a single fdinfo entry.
// Several file descriptors, even across processes, can share one client;
// (PDev, ID) identifies it.
type Client struct {
	Driver  string
	PDev    string
	ID      uint64
	Engines map[string]*Engine
	Memory  map[string]*Memory
}

// Key identifies a client across file descriptors and processes.
func (c *Client) Key() string { return c.PDev + "/" + strconv.FormatUint(c.ID, 10) }

// Parse reads one fdinfo file's text. It returns nil when the file does not
// describe a DRM client (no drm-client-id line).
func Parse(text string) *Client {
	c := &Client{Engines: map[string]*Engine{}, Memory: map[string]*Memory{}}
	hasID := false

	engine := func(name string) *Engine {
		e := c.Engines[name]
		if e == nil {
			e = &Engine{Capacity: 1}
			c.Engines[name] = e
		}
		return e
	}
	memory := func(region string) *Memory {
		m := c.Memory[region]
		if m == nil {
			m = &Memory{}
			c.Memory[region] = m
		}
		return m
	}

	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok || !strings.HasPrefix(key, "drm-") {
			continue
		}
		val = strings.TrimSpace(val)

		switch {
		case key == "drm-driver":
			c.Driver = val
		case key == "drm-pdev":
			c.PDev = val
		case key == "drm-client-id":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				c.ID, hasID = n, true
			}

		case strings.HasPrefix(key, "drm-engine-capacity-"):
			if n, err := strconv.ParseUint(val, 10, 64); err == nil && n > 0 {
				engine(strings.TrimPrefix(key, "drm-engine-capacity-")).Capacity = n
			}
		case strings.HasPrefix(key, "drm-engine-"):
			if n, ok := number(val, "ns"); ok {
				e := engine(strings.TrimPrefix(key, "drm-engine-"))
				e.BusyNS, e.HasNS = n, true
			}
		case strings.HasPrefix(key, "drm-total-cycles-"):
			if n, ok := number(val, ""); ok {
				e := engine(strings.TrimPrefix(key, "drm-total-cycles-"))
				e.TotalCycles, e.HasCycles = n, true
			}
		case strings.HasPrefix(key, "drm-cycles-"):
			if n, ok := number(val, ""); ok {
				e := engine(strings.TrimPrefix(key, "drm-cycles-"))
				e.Cycles, e.HasCycles = n, true
			}

		case strings.HasPrefix(key, "drm-resident-"):
			if n, ok := size(val); ok {
				memory(strings.TrimPrefix(key, "drm-resident-")).Resident = n
			}
		case strings.HasPrefix(key, "drm-total-"):
			if n, ok := size(val); ok {
				memory(strings.TrimPrefix(key, "drm-total-")).Total = n
			}
		case strings.HasPrefix(key, "drm-memory-"): // legacy name for total
			if n, ok := size(val); ok {
				m := memory(strings.TrimPrefix(key, "drm-memory-"))
				if m.Total == 0 {
					m.Total = n
				}
			}
		}
	}
	if !hasID {
		return nil
	}
	// A capacity line can arrive without a busy counter; drop such stubs.
	for name, e := range c.Engines {
		if !e.HasNS && !e.HasCycles {
			delete(c.Engines, name)
		}
	}
	return c
}

// number parses "<uint>" or "<uint> <unit>" where unit must equal want
// (want "" accepts a bare number only).
func number(val, want string) (uint64, bool) {
	f := strings.Fields(val)
	if len(f) == 0 || len(f) > 2 {
		return 0, false
	}
	if len(f) == 2 && f[1] != want {
		return 0, false
	}
	if len(f) == 1 && want != "" && want != "ns" {
		return 0, false
	}
	n, err := strconv.ParseUint(f[0], 10, 64)
	return n, err == nil
}

// size parses a memory value: a plain number of bytes, or one with a
// KiB/MiB/GiB suffix.
func size(val string) (uint64, bool) {
	f := strings.Fields(val)
	if len(f) == 0 || len(f) > 2 {
		return 0, false
	}
	n, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0, false
	}
	if len(f) == 1 {
		return n, true
	}
	switch f[1] {
	case "B":
		return n, true
	case "KiB":
		return n << 10, true
	case "MiB":
		return n << 20, true
	case "GiB":
		return n << 30, true
	}
	return 0, false
}
