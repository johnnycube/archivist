package main

import (
	"runtime"
	"runtime/debug"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/rest"
)

// Stamped at build time via -ldflags "-X main.version=… -X main.commit=…
// -X main.commitDate=…" (Dockerfile). The image is built without .git, so the
// two about the commit come from build arguments; a `go build` in a checkout
// needs neither: the toolchain records them.
var (
	version    = "dev"
	commit     = ""
	commitDate = "" // RFC 3339; of the commit, not of the build: the same source gives the same binary
)

// buildInfo is what this binary knows about itself.
func buildInfo() rest.BuildInfo {
	var settings []debug.BuildSetting
	if bi, ok := debug.ReadBuildInfo(); ok {
		settings = bi.Settings
	}
	return describeBuild(version, commit, commitDate, settings)
}

// describeBuild prefers the stamped commit; without one it takes the one the
// toolchain recorded, together with its date: the two are never mixed. A date
// that is not one is left out.
func describeBuild(version, commit, commitDate string, settings []debug.BuildSetting) rest.BuildInfo {
	b := rest.BuildInfo{
		Version: version, Commit: commit,
		GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
	}
	if commit == "" {
		commitDate = ""
		for _, s := range settings {
			switch s.Key {
			case "vcs.revision":
				b.Commit = s.Value
			case "vcs.time":
				commitDate = s.Value
			case "vcs.modified":
				b.Modified = s.Value == "true"
			}
		}
	}
	if t, err := time.Parse(time.RFC3339, commitDate); err == nil {
		b.CommitDate = t.UTC()
	}
	return b
}
