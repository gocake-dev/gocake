package core

import (
	"runtime/debug"
	"testing"
)

// TestVersionFromBuildInfo checks where the version comes from: an
// application sees the version of the gocake module it requires (or of its
// replacement), and a build from a working tree has no version to report,
// which the help and version commands show as "unknown".
func TestVersionFromBuildInfo(t *testing.T) {
	cases := []struct {
		name string
		info debug.BuildInfo
		want string
	}{
		{"dependency", debug.BuildInfo{
			Main: debug.Module{Path: "example.com/app", Version: "(devel)"},
			Deps: []*debug.Module{{Path: "golang.org/x/text", Version: "v0.1.0"}, {Path: ModulePath, Version: "v5.2.9"}},
		}, "v5.2.9"},
		{"replaced by a release", debug.BuildInfo{
			Main: debug.Module{Path: "example.com/app"},
			Deps: []*debug.Module{{Path: ModulePath, Version: "v1.0.0", Replace: &debug.Module{Path: "example.com/fork", Version: "v1.0.1"}}},
		}, "v1.0.1"},
		{"replaced by a directory", debug.BuildInfo{
			Main: debug.Module{Path: "example.com/app"},
			Deps: []*debug.Module{{Path: ModulePath, Version: "v1.0.0", Replace: &debug.Module{Path: "../gocake"}}},
		}, UnknownVersion},
		{"main module from a working tree", debug.BuildInfo{Main: debug.Module{Path: ModulePath, Version: "(devel)"}}, UnknownVersion},
		{"main module released", debug.BuildInfo{Main: debug.Module{Path: ModulePath, Version: "v0.3.0"}}, "v0.3.0"},
		{"not a dependency", debug.BuildInfo{Main: debug.Module{Path: "example.com/app"}}, UnknownVersion},
	}
	for _, c := range cases {
		if got := versionFrom(&c.info); got != c.want {
			t.Errorf("%s: versionFrom = %q, want %q", c.name, got, c.want)
		}
	}
	if got := Version(); got != UnknownVersion {
		t.Errorf("Version() in gocake's own tests = %q, want %q", got, UnknownVersion)
	}
}
