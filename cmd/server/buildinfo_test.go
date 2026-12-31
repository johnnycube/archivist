package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"regexp"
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

// The linker ignores -X for a variable that is not there, so a renamed one
// would quietly leave the images without their version.
func TestDockerfileStampsVariablesThatExist(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "buildinfo.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.VAR {
			for _, spec := range g.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					declared[name.Name] = true
				}
			}
		}
	}
	dockerfile, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	stamped := map[string]bool{}
	for _, m := range regexp.MustCompile(`-X main\.(\w+)=`).FindAllSubmatch(dockerfile, -1) {
		stamped[string(m[1])] = true
	}
	if len(declared) != 3 || !maps.Equal(declared, stamped) {
		t.Errorf("buildinfo.go declares %v, the Dockerfile stamps %v", declared, stamped)
	}
}
