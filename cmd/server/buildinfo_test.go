package main

import (
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/rest"
)

func TestDescribeBuild(t *testing.T) {
	recorded := []debug.BuildSetting{
		{Key: "vcs", Value: "git"},
		{Key: "vcs.revision", Value: "bbbb"},
		{Key: "vcs.time", Value: "2026-02-02T02:02:02Z"},
		{Key: "vcs.modified", Value: "true"},
	}
	stampedAt := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		commit, date string
		settings     []debug.BuildSetting
		want         rest.BuildInfo
	}{
		"stamped": {"aaaa", "2026-01-01T10:00:00+01:00", nil, rest.BuildInfo{Commit: "aaaa", CommitDate: stampedAt}},
		"stamped wins over recorded": {
			"aaaa", "", recorded,
			rest.BuildInfo{Commit: "aaaa"}, // and does not borrow the other commit's date
		},
		"recorded by the toolchain": {
			"", "2026-01-01T10:00:00Z", recorded,
			rest.BuildInfo{Commit: "bbbb", CommitDate: time.Date(2026, 2, 2, 2, 2, 2, 0, time.UTC), Modified: true},
		},
		"nothing known": {"", "", nil, rest.BuildInfo{}},
		"not a date":    {"aaaa", "yesterday", nil, rest.BuildInfo{Commit: "aaaa"}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.want.Version = "1.2.3"
			tc.want.GoVersion, tc.want.Platform = runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH
			if got := describeBuild("1.2.3", tc.commit, tc.date, tc.settings); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
