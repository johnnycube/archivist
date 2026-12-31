package rest_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// exportLines splits an export into its event lines and its trailer (nil
// when the stream ended without one).
func exportLines(t *testing.T, body string) (events []map[string]any, trailer map[string]any) {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatalf("line %q is not JSON: %v", sc.Text(), err)
		}
		if x, ok := line["export"].(map[string]any); ok {
			if trailer != nil {
				t.Fatal("two trailers")
			}
			trailer = x
			continue
		}
		if trailer != nil {
			t.Fatal("an event after the trailer")
		}
		events = append(events, line)
	}
	return events, trailer
}

func exportSeed(n int) []domain.Event {
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	evs := make([]domain.Event, 0, n+2)
	for i := range n {
		source := "reddit"
		if i%4 == 0 {
			source = "spotify"
		}
		evs = append(evs, domain.Event{
			SourceID: source, ExternalID: fmt.Sprintf("e%05d", i), Type: source + ".thing",
			Category: domain.CategoryContent, OccurredAt: at.Add(time.Duration(i) * time.Minute), Title: fmt.Sprintf("event %d", i),
		})
	}
	// Undated events are the tail of the timeline; the export reaches them too.
	for _, ext := range []string{"undated-1", "undated-2"} {
		evs = append(evs, domain.Event{SourceID: "reddit", ExternalID: ext, Type: "reddit.vote", Category: domain.CategoryReaction})
	}
	return evs
}

func TestExportStreamsTheWholeArchiveInTimelineOrder(t *testing.T) {
	deps := newDeps(t)
	h := rest.New(app.New(deps), false).Handler()
	me := signup(t, h)
	const n = 2*app.MaxPageLimit + 203 // three pages and a bit
	seedEvents(t, h, me, deps.Events, exportSeed(n)...)

	if rec := request(h, "GET", "/api/export/events", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("export without a session = %d; want 401", rec.Code)
	}
	for _, bad := range []string{"?tz=Nowhere/Land", "?category=nonsense", "?from=yesterday"} {
		if rec := request(h, "GET", "/api/export/events"+bad, "", nil, me); rec.Code != http.StatusBadRequest {
			t.Errorf("export%s = %d; want 400", bad, rec.Code)
		}
	}

	rec := request(h, "GET", "/api/export/events?cursor=ignored&limit=1", "", nil, me)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export = %d, headers %v", rec.Code, rec.Header())
	}
	if raw := rec.Body.String(); strings.Contains(raw, "user_id") || strings.Contains(raw, "account_id") {
		t.Fatal("the export carries internal ids")
	}
	events, trailer := exportLines(t, rec.Body.String())
	if trailer == nil || trailer["complete"] != true || trailer["events"] != float64(n+2) || len(events) != n+2 {
		t.Fatalf("export: %d events, trailer %v; want %d", len(events), trailer, n+2)
	}
	seen := map[string]bool{}
	for i, e := range events {
		id, _ := e["id"].(string)
		if id == "" || seen[id] {
			t.Fatalf("line %d: id %q missing or repeated", i, id)
		}
		seen[id] = true
	}
	// Newest first, undated last: the timeline's order.
	if events[0]["external_id"] != fmt.Sprintf("e%05d", n-1) || events[n-1]["external_id"] != "e00000" ||
		!strings.HasPrefix(events[n]["external_id"].(string), "undated-") {
		t.Errorf("order: first %v, last dated %v, then %v", events[0]["external_id"], events[n-1]["external_id"], events[n]["external_id"])
	}

	// The timeline's filters apply.
	rec = request(h, "GET", "/api/export/events?source=spotify", "", nil, me)
	events, trailer = exportLines(t, rec.Body.String())
	want := (n + 3) / 4
	if trailer == nil || len(events) != want {
		t.Fatalf("filtered export: %d events, trailer %v; want %d", len(events), trailer, want)
	}
	for _, e := range events {
		if e["source_id"] != "spotify" {
			t.Fatalf("filtered export carries %v", e["source_id"])
		}
	}

	// Another account exports its own archive: nothing, completely.
	rec = request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, nil)
	other := cookieNamed(rec, rest.CookieName)
	rec = request(h, "GET", "/api/export/events", "", nil, other)
	events, trailer = exportLines(t, rec.Body.String())
	if rec.Code != http.StatusOK || len(events) != 0 || trailer == nil || trailer["events"] != float64(0) {
		t.Errorf("another account's export = %d, %d events, trailer %v; want an empty, complete one", rec.Code, len(events), trailer)
	}
}

// failingEvents is an event store whose Timeline fails from its nth call on,
// or blocks until released.
type failingEvents struct {
	app.EventRepository
	calls   atomic.Int32
	failAt  int32
	blocked chan struct{} // closed when a Timeline call is waiting
	release chan struct{}
}

func (f *failingEvents) Timeline(ctx context.Context, q app.Query) (app.Page, error) {
	n := f.calls.Add(1)
	if f.failAt > 0 && n >= f.failAt {
		return app.Page{}, errors.New("connection lost")
	}
	if f.release != nil && n == 1 {
		close(f.blocked)
		<-f.release
	}
	return f.EventRepository.Timeline(ctx, q)
}

// A failure before the first line is an ordinary error response; one after it
// can only cut the stream short, and the missing trailer says so.
func TestExportThatFailsHasNoTrailer(t *testing.T) {
	for name, c := range map[string]struct {
		failAt     int32
		wantStatus int
	}{
		"before the first page": {1, http.StatusInternalServerError},
		"on the second page":    {2, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			deps := newDeps(t)
			inner := deps.Events
			store := &failingEvents{EventRepository: inner}
			deps.Events = store
			h := rest.New(app.New(deps), false).Handler()
			me := signup(t, h)
			seedEvents(t, h, me, inner, exportSeed(app.MaxPageLimit+10)...)
			store.failAt = store.calls.Load() + c.failAt

			rec := request(h, "GET", "/api/export/events", "", nil, me)
			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d; want %d", rec.Code, c.wantStatus)
			}
			if strings.Contains(rec.Body.String(), "connection lost") {
				t.Error("the cause reached the client")
			}
			if rec.Code != http.StatusOK {
				return
			}
			events, trailer := exportLines(t, rec.Body.String())
			if trailer != nil || len(events) != app.MaxPageLimit {
				t.Errorf("cut export: %d events, trailer %v; want one page and no trailer", len(events), trailer)
			}
		})
	}
}

func TestOneExportPerAccountAtATime(t *testing.T) {
	deps := newDeps(t)
	inner := deps.Events
	store := &failingEvents{EventRepository: inner, blocked: make(chan struct{}), release: make(chan struct{})}
	deps.Events = store
	h := rest.New(app.New(deps), false).Handler()
	me := signup(t, h)
	rec := request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, nil)
	other := cookieNamed(rec, rest.CookieName)
	seedEvents(t, h, me, inner, exportSeed(3)...)
	store.calls.Store(0)

	first := make(chan int, 1)
	go func() { first <- request(h, "GET", "/api/export/events", "", nil, me).Code }()
	<-store.blocked

	rec = request(h, "GET", "/api/export/events", "", nil, me)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("a second export of the same account = %d; want 429 with Retry-After", rec.Code)
	}
	if rec := request(h, "GET", "/api/export/events", "", nil, other); rec.Code != http.StatusOK {
		t.Errorf("another account's export meanwhile = %d; want 200", rec.Code)
	}
	close(store.release)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("the first export = %d", code)
	}
	if rec := request(h, "GET", "/api/export/events", "", nil, me); rec.Code != http.StatusOK {
		t.Errorf("an export after the first finished = %d; want 200", rec.Code)
	}
}
