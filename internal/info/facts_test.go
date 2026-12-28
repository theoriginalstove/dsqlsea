package info

import (
	"runtime/debug"
	"testing"
)

func TestResolve(t *testing.T) {
	main := func(path, version string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: path, Version: version}}
	}
	dependency := main("example.com/app", "v9.9.9")
	dependency.Deps = []*debug.Module{{Path: modulePath, Version: "v1.2.3"}}

	tests := []struct {
		name     string
		override string
		info     *debug.BuildInfo
		want     string
	}{
		{"override", "v4.5.6", main(modulePath, "v1.2.3"), "v4.5.6"},
		{"main module", "", main(modulePath, "v1.2.3"), "v1.2.3"},
		{"main module without version", "", main(modulePath, ""), devel},
		{"dependency", "", dependency, "v1.2.3"},
		{"unrelated module", "", main("example.com/app", "v9.9.9"), devel},
		{"no build info", "", nil, devel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolve(tt.override, func() (*debug.BuildInfo, bool) {
				return tt.info, tt.info != nil
			})
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
