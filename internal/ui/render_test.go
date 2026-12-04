package ui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sudarshanmg/gpuwho/internal/drm"
)

func TestHuman(t *testing.T) {
	cases := map[uint64]string{0: "-", 512: "512B", 1536: "1.5K", 386 << 20: "386M", 3 << 30: "3.0G"}
	for in, want := range cases {
		if got := human(in); got != want {
			t.Errorf("human(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestTablePlain(t *testing.T) {
	rows := []drm.Row{{PID: 656, Name: "Hyprland", Driver: "i915", PDev: "0000:00:02.0",
		Engines: []drm.EngineUsage{{Name: "render", Percent: 28.9}}, Busiest: 28.9, Resident: 387 << 20}}
	devs := []drm.Device{{Driver: "i915", PDev: "0000:00:02.0", Engines: []drm.EngineUsage{{Name: "render", Percent: 35.1}}}}
	var b bytes.Buffer
	Table(&b, rows, devs, Options{Width: 80, Hidden: 2})
	out := b.String()
	for _, want := range []string{"i915  0000:00:02.0", "render", "35.1%", "Hyprland", "28.9%", "387M", "2 user processes"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("colour codes in plain output")
	}
}
