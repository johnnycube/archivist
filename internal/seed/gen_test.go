package seed

import (
	"testing"
	"time"
)

// Something that goes on for some days ends before now, whenever it begins.
func TestSinceBefore(t *testing.T) {
	g := newGen()
	g.now = time.Date(2026, 1, 30, 0, 0, 0, 0, time.UTC)
	last := g.now.AddDate(0, 0, -40)
	for range 200 {
		if at := g.sinceBefore(2026, 40); at.After(last) {
			t.Fatalf("%v is too late", at)
		}
	}
}
