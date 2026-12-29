package porttest

import (
	"fmt"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// RunConnections checks Accounts.List and the timeline's connection filter
// (Query.Accounts) against one store: the two only mean something together.
func RunConnections(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("a user's connections are listed with their event counts", func(t *testing.T) { connectionsListed(t, newStore) })
	t.Run("the timeline narrows to connections, and only the user's own", func(t *testing.T) { connectionsFilter(t, newStore) })
}

// connectionFixture is alice with two reddit connections (3 and 1 events)
// and an empty spotify one, and bob with one reddit event.
type connectionFixture struct {
	s                         Store
	alice, bob                string
	main, alt, empty, bobMain string
}

func newConnectionFixture(t *testing.T, newStore func(t *testing.T) Store) connectionFixture {
	t.Helper()
	s := newStore(t)
	env := EnvFrom(s.Users, s.Accounts, s.Jobs)
	f := connectionFixture{s: s, alice: env.NewUser(t), bob: env.NewUser(t)}
	f.main = env.NewLabeledAccount(t, f.alice, "reddit", "main")
	f.alt = env.NewLabeledAccount(t, f.alice, "reddit", "alt")
	f.empty = env.NewLabeledAccount(t, f.alice, "spotify", "")
	f.bobMain = env.NewLabeledAccount(t, f.bob, "reddit", "main")
	save := func(user, account, id string, day int) {
		t.Helper()
		ev := domain.Event{
			SourceID: "reddit", ExternalID: id, Type: "reddit.comment", Category: domain.CategoryContent,
			Title: id, OccurredAt: t0.Add(time.Duration(day) * 24 * time.Hour),
		}
		if _, _, err := s.Events.Save(ctx, user, account, ev); err != nil {
			t.Fatalf("Save(%s): %v", id, err)
		}
	}
	save(f.alice, f.main, "m1", 1)
	save(f.alice, f.main, "m2", 2)
	save(f.alice, f.main, "m3", 3)
	save(f.alice, f.alt, "a1", 4)
	save(f.bob, f.bobMain, "b1", 5)
	return f
}

func connectionsListed(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	got, err := f.s.Accounts.List(ctx, f.alice)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, a := range got {
		lines = append(lines, fmt.Sprintf("%s/%s=%d", a.Source, a.Label, a.Events))
		if a.CreatedAt.IsZero() {
			t.Errorf("%s/%s has no creation time", a.Source, a.Label)
		}
	}
	// By source, then label; the empty label is "default".
	want := "[reddit/alt=1 reddit/main=3 spotify/default=0]"
	if fmt.Sprint(lines) != want {
		t.Fatalf("alice's connections = %v; want %s", lines, want)
	}
	if got[0].ID != f.alt || got[1].ID != f.main || got[2].ID != f.empty {
		t.Errorf("ids = %s %s %s; want those Ensure returned", got[0].ID, got[1].ID, got[2].ID)
	}
	bobs, err := f.s.Accounts.List(ctx, f.bob)
	if err != nil || len(bobs) != 1 || bobs[0].ID != f.bobMain || bobs[0].Events != 1 {
		t.Errorf("bob's connections = %+v, %v", bobs, err)
	}
	for _, nobody := range []string{"", "no-such-user", "00000000-0000-4000-8000-000000000000"} {
		if got, err := f.s.Accounts.List(ctx, nobody); err != nil || len(got) != 0 {
			t.Errorf("List(%q) = %+v, %v; want nothing", nobody, got, err)
		}
	}
}

func connectionsFilter(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	titles := func(user string, accounts ...string) string {
		t.Helper()
		page, err := f.s.Events.Timeline(ctx, app.Query{UserID: user, Accounts: accounts, Limit: 50})
		if err != nil {
			t.Fatalf("Timeline(%v): %v", accounts, err)
		}
		var out []string
		for _, e := range page.Events {
			out = append(out, e.Title)
		}
		if page.Total != len(out) {
			t.Errorf("Timeline(%v): total %d, %d events", accounts, page.Total, len(out))
		}
		return fmt.Sprint(out)
	}
	for _, tc := range []struct {
		name     string
		user     string
		accounts []string
		want     string
	}{
		{"no filter", f.alice, nil, "[a1 m3 m2 m1]"},
		{"one connection", f.alice, []string{f.main}, "[m3 m2 m1]"},
		{"the other", f.alice, []string{f.alt}, "[a1]"},
		{"both", f.alice, []string{f.alt, f.main}, "[a1 m3 m2 m1]"},
		{"an empty one", f.alice, []string{f.empty}, "[]"},
		{"somebody else's", f.alice, []string{f.bobMain}, "[]"},
		{"somebody else's beside an own", f.alice, []string{f.bobMain, f.alt}, "[a1]"},
		{"not an id", f.alice, []string{"x' OR '1'='1"}, "[]"},
		{"not an id beside an own", f.alice, []string{"nope", f.main}, "[m3 m2 m1]"},
		{"an id that is nobody's", f.alice, []string{"00000000-0000-4000-8000-000000000000"}, "[]"},
		{"bob with alice's", f.bob, []string{f.main}, "[]"},
	} {
		if got := titles(tc.user, tc.accounts...); got != tc.want {
			t.Errorf("%s: %s; want %s", tc.name, got, tc.want)
		}
	}
	// The histogram follows the same filter.
	buckets, err := f.s.Events.Histogram(ctx, app.Query{UserID: f.alice, Accounts: []string{f.alt}})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range buckets {
		for _, c := range b.Counts {
			n += c
		}
	}
	if n != 1 {
		t.Errorf("histogram under the connection filter counts %d events; want 1", n)
	}
}
