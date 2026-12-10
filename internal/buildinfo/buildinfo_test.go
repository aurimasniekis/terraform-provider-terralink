package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	module := func(v string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "example.com/m", Version: v}}
	}
	for _, tc := range []struct {
		name   string
		linked string
		info   *debug.BuildInfo
		want   string
	}{
		{"ldflags set wins over module version", "0.1.0-rc1", module("v0.2.0"), "0.1.0-rc1"},
		{"ldflags set without build info", "0.1.0", nil, "0.1.0"},
		{"dev falls back to module version", "dev", module("v0.1.0"), "v0.1.0"},
		{"devel build stays dev", "dev", module("(devel)"), "dev"},
		{"empty module version stays dev", "dev", module(""), "dev"},
		{"missing build info stays dev", "dev", nil, "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Version(tc.linked, tc.info); got != tc.want {
				t.Fatalf("Version(%q) = %q, want %q", tc.linked, got, tc.want)
			}
		})
	}
}

func TestCurrentNeverEmpty(t *testing.T) {
	if got := Current("dev"); got == "" {
		t.Fatal("Current returned an empty version")
	}
}
