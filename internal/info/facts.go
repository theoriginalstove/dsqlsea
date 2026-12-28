package info

import "runtime/debug"

const (
	modulePath = "github.com/theoriginalstove/dsqlsea"
	devel      = "(devel)"
)

// version overrides the detected version. It is set with
// -ldflags "-X github.com/theoriginalstove/dsqlsea/internal/info.version=v1.2.3"
// for builds that have no module or git metadata.
var version string

// Version is the dsqlsea version. The git tag is the source of truth: Go
// records it for `go install ...@v1.2.3` and for builds from a git checkout,
// where untagged commits get a pseudo-version.
var Version = resolve(version, debug.ReadBuildInfo)

func resolve(override string, read func() (*debug.BuildInfo, bool)) string {
	if override != "" {
		return override
	}
	bi, ok := read()
	if !ok {
		return devel
	}
	if bi.Main.Path == modulePath {
		if bi.Main.Version != "" {
			return bi.Main.Version
		}
		return devel
	}
	// dsqlsea is a dependency of the program being built.
	for _, dep := range bi.Deps {
		if dep.Path == modulePath && dep.Version != "" {
			return dep.Version
		}
	}
	return devel
}
