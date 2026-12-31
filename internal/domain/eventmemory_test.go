package domain

import (
	"encoding/json"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type named string

func heap() int {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int(m.HeapAlloc)
}

func TestDetachedIsTheSameEvent(t *testing.T) {
	n := 7
	var none map[string]any
	ev := Event{
		SourceID: "s", ExternalID: "id", Type: "s.t", Category: CategoryMessage, OccurredAt: time.Now(),
		Actor: "me", Title: "title", Body: "body", ThreadExternalID: "t", ParentExternalID: "p",
		Targets: []Target{{TargetSource: "x", TargetExternalID: "y", TargetURL: "z"}},
		Media:   []Media{{BlobKey: "k", MIME: "m"}, {URL: "u"}},
		Metadata: map[string]any{
			"text": "x", "number": 1.5, "nil": nil, "none": none, "named": named("n"), "pointer": &n,
			"list": []any{"a", nil, map[string]any{}}, "maps": []map[string]string{{"a": "b"}, {}},
			"raw": json.RawMessage(`{"a":1}`), "raws": []json.RawMessage{[]byte("1"), nil}, "empty": []string{},
			"struct": struct {
				A string
				T time.Time
			}{"a", time.Now()},
		},
	}
	if got, size := ev.Detached(); !reflect.DeepEqual(got, ev) || size < 500 {
		t.Errorf("%d bytes:\n%+v\n%+v", size, got, ev)
	}
	if got, size := (Event{}).Detached(); !reflect.DeepEqual(got, Event{}) || size == 0 {
		t.Errorf("empty event: %d bytes, %+v", size, got)
	}
}

// Whatever part of a long text an event has, the text is not kept with it.
func TestDetachedLetsGoOfTheRecord(t *testing.T) {
	long := strings.Repeat("x", 64<<20)
	ev, _ := Event{
		Title: long[:5], Media: []Media{{URL: long[1:6]}}, Targets: []Target{{TargetURL: long[2:7]}},
		Metadata: map[string]any{long[:1]: []any{long[3:8]}, "raw": json.RawMessage(long)[:2:2], "s": []named{named(long[4:9])}},
	}.Detached()
	before := heap()
	runtime.KeepAlive(long)
	long = ""
	if freed := before - heap(); freed < 60<<20 {
		t.Errorf("only %d bytes were freed", freed)
	}
	runtime.KeepAlive(ev)
}

// The size counts what the values take in memory, which is a hundred times
// what they take as JSON.
func TestDetachedSize(t *testing.T) {
	for name, value := range map[string]any{
		"empty maps": slicesOf(9000, func() map[string]string { return map[string]string{} }),
		"small maps": slicesOf(9000, func() any { return map[string]any{"a": 0.0} }),
		"maps of 9": slicesOf(3000, func() any {
			return map[string]any{"a": 1, "b": 1, "c": 1, "d": 1, "e": 1, "f": 1, "g": 1, "h": 1, "i": 1}
		}),
		"texts":  slicesOf(9000, func() string { return "text" }),
		"lists":  slicesOf(9000, func() any { return []any{"a"} }),
		"nested": []any{[]any{[]any{slicesOf(9000, func() any { return map[string]any{} })}}},
	} {
		ev := Event{Metadata: map[string]any{"v": value}}
		before := heap()
		copied, size := ev.Detached()
		if took := heap() - before; size < took*6/10 || size > took*2 {
			t.Errorf("%s: %d bytes counted, %d taken", name, size, took)
		}
		runtime.KeepAlive(copied)
		runtime.KeepAlive(ev)
	}
}

func slicesOf[T any](n int, value func() T) []T {
	s := make([]T, n)
	for i := range s {
		s[i] = value()
	}
	return s
}
