package porttest

import (
	"fmt"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// RunThreads checks the conversation filter (Query.Thread) against one
// store, on every read that takes filters.
func RunThreads(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("a conversation is one connection's and one source's events with that thread id", func(t *testing.T) { threadsFilter(t, newStore) })
	t.Run("so on later pages, the collapsed timeline and the histograms", func(t *testing.T) { threadsOtherReads(t, newStore) })
}

// threadFixture is alice with thread "t1" (x1–x3) and "t2" (y1) and an
// event in no thread (n1) on one connection, the same thread id on a second
// connection (z1) and under another source on the first (s1); bob has the
// same thread id too (b1).
type threadFixture struct {
	s                  Store
	alice, bob         string
	main, alt, bobMain string
}

func newThreadFixture(t *testing.T, newStore func(t *testing.T) Store) threadFixture {
	t.Helper()
	s := newStore(t)
	env := EnvFrom(s.Users, s.Accounts, s.Jobs)
	f := threadFixture{s: s, alice: env.NewUser(t), bob: env.NewUser(t)}
	f.main = env.NewLabeledAccount(t, f.alice, "reddit", "main")
	f.alt = env.NewLabeledAccount(t, f.alice, "reddit", "alt")
	f.bobMain = env.NewLabeledAccount(t, f.bob, "reddit", "main")
	save := func(user, account, source, id, thread string, day int) {
		t.Helper()
		ev := domain.Event{
			SourceID: source, ExternalID: id, Type: source + ".message", Category: domain.CategoryContent,
			Title: id, ThreadExternalID: thread, OccurredAt: t0.Add(time.Duration(day) * 24 * time.Hour),
		}
		if _, _, err := s.Events.Save(ctx, user, account, ev); err != nil {
			t.Fatalf("Save(%s): %v", id, err)
		}
	}
	save(f.alice, f.main, "reddit", "x1", "t1", 1)
	save(f.alice, f.main, "reddit", "x2", "t1", 2)
	save(f.alice, f.main, "reddit", "x3", "t1", 3)
	save(f.alice, f.main, "reddit", "y1", "t2", 4)
	save(f.alice, f.main, "reddit", "n1", "", 5)
	save(f.alice, f.alt, "reddit", "z1", "t1", 6)
	save(f.alice, f.main, "other", "s1", "t1", 7)
	save(f.bob, f.bobMain, "reddit", "b1", "t1", 8)
	return f
}

func (f threadFixture) key(account, source, thread string) *app.ThreadKey {
	return &app.ThreadKey{AccountID: account, SourceID: source, ThreadID: thread}
}

func threadsFilter(t *testing.T, newStore func(t *testing.T) Store) {
	f := newThreadFixture(t, newStore)
	titles := func(user string, q app.Query) string {
		t.Helper()
		q.UserID, q.Limit = user, 50
		page, err := f.s.Events.Timeline(ctx, q)
		if err != nil {
			t.Fatalf("Timeline(%+v): %v", q.Thread, err)
		}
		out := []string{}
		for _, e := range page.Events {
			out = append(out, e.Title)
		}
		if page.Total != len(out) {
			t.Errorf("Timeline(%+v): total %d, %d events", q.Thread, page.Total, len(out))
		}
		return fmt.Sprint(out)
	}
	for _, tc := range []struct {
		name string
		user string
		q    app.Query
		want string
	}{
		{"no filter", f.alice, app.Query{}, "[s1 z1 n1 y1 x3 x2 x1]"},
		{"a conversation", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t1")}, "[x3 x2 x1]"},
		{"another on the connection", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t2")}, "[y1]"},
		{"the same thread id on another connection", f.alice, app.Query{Thread: f.key(f.alt, "reddit", "t1")}, "[z1]"},
		{"the same thread id under another source", f.alice, app.Query{Thread: f.key(f.main, "other", "t1")}, "[s1]"},
		{"a thread id nothing has", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t9")}, "[]"},
		{"an empty thread id is not 'the events without one'", f.alice, app.Query{Thread: f.key(f.main, "reddit", "")}, "[]"},
		{"a pattern is not matched", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t%")}, "[]"},
		{"somebody else's connection", f.alice, app.Query{Thread: f.key(f.bobMain, "reddit", "t1")}, "[]"},
		{"bob with alice's", f.bob, app.Query{Thread: f.key(f.main, "reddit", "t1")}, "[]"},
		{"bob's own", f.bob, app.Query{Thread: f.key(f.bobMain, "reddit", "t1")}, "[b1]"},
		{"an account that is not an id", f.alice, app.Query{Thread: f.key("x' OR '1'='1", "reddit", "t1")}, "[]"},
		{"with another filter", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t1"), From: t0.Add(36 * time.Hour)}, "[x3 x2]"},
		{"with a connection filter that excludes it", f.alice, app.Query{Thread: f.key(f.main, "reddit", "t1"), Accounts: []string{f.alt}}, "[]"},
	} {
		if got := titles(tc.user, tc.q); got != tc.want {
			t.Errorf("%s: %s; want %s", tc.name, got, tc.want)
		}
	}
}

// threadsOtherReads: the filter holds on every other read of the events.
func threadsOtherReads(t *testing.T, newStore func(t *testing.T) Store) {
	f := newThreadFixture(t, newStore)
	q := app.Query{UserID: f.alice, Thread: f.key(f.main, "reddit", "t1")}
	first := q
	first.Limit = 2
	page, err := f.s.Events.Timeline(ctx, first)
	if err != nil || len(page.Events) != 2 || page.NextCursor == "" {
		t.Fatalf("first page = %d events, cursor %q, %v", len(page.Events), page.NextCursor, err)
	}
	first.Cursor = page.NextCursor
	if next, err := f.s.Events.Timeline(ctx, first); err != nil || len(next.Events) != 1 || next.Events[0].Title != "x1" || next.NextCursor != "" {
		t.Fatalf("second page = %+v, %v; want x1 alone", next.Events, err)
	}

	if n, total := collapsedCount(t, f, q); n != 3 || total != 3 {
		t.Errorf("collapsed: %d events in the items, total %d; want 3", n, total)
	}

	count := func(buckets []app.HistogramBucket, err error) int {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, b := range buckets {
			for _, c := range b.Counts {
				n += c
			}
		}
		return n
	}
	if n := count(f.s.Events.Histogram(ctx, q)); n != 3 {
		t.Errorf("histogram counts %d events; want 3", n)
	}
	if n := count(f.s.Events.HistogramByCategory(ctx, q)); n != 3 {
		t.Errorf("category histogram counts %d events; want 3", n)
	}
}

// collapsedCount is how many events the collapsed page of q stands for, and
// the total it reports.
func collapsedCount(t *testing.T, f threadFixture, q app.Query) (n, total int) {
	t.Helper()
	q.Limit = 50
	page, err := f.s.Events.Collapsed(ctx, q, app.CollapseRule{Gap: 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range page.Items {
		if it.Event != nil {
			n++
		} else {
			n += it.Cluster.Count
		}
	}
	return n, page.Total
}
