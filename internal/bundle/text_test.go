package bundle

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRepeatedName(t *testing.T) {
	long := strings.Repeat("ä", 1000)
	for _, name := range []string{"", "Chat History with jane:", strings.Repeat("x", maxRepeatedName)} {
		if got := RepeatedName(name); got != name {
			t.Errorf("%q became %q", name, got)
		}
	}
	a, b := RepeatedName(long+"a"), RepeatedName(long+"b")
	if a == b || a != RepeatedName(long+"a") || len(a) > maxRepeatedName || !strings.HasPrefix(a, long[:400]) {
		t.Errorf("%q and %q", a, b)
	}
}

func TestParseTime(t *testing.T) {
	if got, err := ParseTime(time.RFC3339, "2024-01-02T03:04:05Z"); err != nil || got.Year() != 2024 {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := ParseTime(time.RFC3339, strings.Repeat("x", 1<<20)); err == nil || len(err.Error()) > 100 {
		t.Error("a long text is no time, and is not in the error")
	}
}

// Every array that is skipped is reported with its name, however long.
func TestSkippedNamesAreShort(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	doc := `{"` + long + `":{"a":[1]` + strings.Repeat(`,"a":[1]`, 99) + `},"` + long + `":[1]}`
	n := 0
	err := StreamJSONArraysReport(strings.NewReader(doc), []string{"b"}, func(string, json.RawMessage) error { return nil }, func(s SkippedArray) error {
		if n++; len(s.Key) > 2*maxRepeatedName {
			t.Fatalf("a name of %d bytes", len(s.Key))
		}
		return nil
	})
	if err != nil || n != 101 {
		t.Errorf("%d arrays, %v", n, err)
	}
}
