package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

func TestAConversationIsFoundThroughOneOfItsEvents(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	a := app.New(app.Deps{Users: store.Users, Accounts: store.Accounts, Events: store.Events})
	ids := map[string]string{}
	save := func(email, source, id, thread string, day int) string {
		t.Helper()
		u, ok, err := store.Users.ByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			if u, err = store.Users.Create(ctx, email, "hash"); err != nil {
				t.Fatal(err)
			}
		}
		acc, err := store.Accounts.Ensure(ctx, u.ID, source, "")
		if err != nil {
			t.Fatal(err)
		}
		se, _, err := store.Events.Save(ctx, u.ID, acc, domain.Event{
			SourceID: source, ExternalID: id, Type: source + ".message", Category: domain.CategoryMessage,
			Title: id, ThreadExternalID: thread, OccurredAt: time.Date(2020, 1, day, 0, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = se.ID
		return u.ID
	}
	me := save("me@example.com", "telegram", "a1", "chat-a", 1)
	save("me@example.com", "telegram", "a2", "chat-a", 2)
	save("me@example.com", "telegram", "b1", "chat-b", 3)
	save("me@example.com", "telegram", "lone", "", 4)
	save("me@example.com", "whatsapp", "w1", "chat-a", 5)
	other := save("other@example.com", "telegram", "o1", "chat-a", 6)

	titles := func(user, of string) (string, error) {
		page, err := a.Timeline.Query(ctx, app.Query{UserID: user, ThreadOf: of})
		out := []string{}
		for _, e := range page.Events {
			out = append(out, e.Title)
		}
		return fmt.Sprint(out), err
	}
	// Any event of the conversation names it, and only its own connection's
	// events with that thread id are part of it.
	for _, of := range []string{"a1", "a2"} {
		if got, err := titles(me, ids[of]); err != nil || got != "[a2 a1]" {
			t.Errorf("the conversation of %s = %s, %v; want [a2 a1]", of, got, err)
		}
	}
	if got, err := titles(me, ids["w1"]); err != nil || got != "[w1]" {
		t.Errorf("the same thread id at another source = %s, %v; want [w1]", got, err)
	}
	// No conversation: an event in none, no such event, and somebody else's
	// event — which must look exactly like no event.
	for name, id := range map[string]string{"an event in no thread": ids["lone"], "no such event": "00000000-0000-4000-8000-000000000000", "not an id": "x", "somebody else's event": ids["o1"]} {
		if got, err := titles(me, id); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("%s = %s, %v; want ErrNotFound", name, got, err)
		}
	}
	if got, err := titles(other, ids["a1"]); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("my event as the other user = %s, %v; want ErrNotFound", got, err)
	}

	// Every read that takes filters.
	q := app.Query{UserID: me, ThreadOf: ids["a1"]}
	col, err := a.Timeline.QueryCollapsed(ctx, q, app.CollapseRule{})
	if err != nil || col.Total != 2 {
		t.Errorf("collapsed: total %d, %v; want 2", col.Total, err)
	}
	for _, by := range []app.HistogramKey{app.HistogramBySource, app.HistogramByCategory} {
		buckets, err := a.Timeline.Histogram(ctx, q, by)
		n := 0
		for _, b := range buckets {
			for _, c := range b.Counts {
				n += c
			}
		}
		if err != nil || n != 2 {
			t.Errorf("histogram by %s counts %d, %v; want 2", by, n, err)
		}
	}
	exported := 0
	if err := a.Timeline.Export(ctx, q, func(evs []domain.StoredEvent) error { exported += len(evs); return nil }); err != nil || exported != 2 {
		t.Errorf("export: %d events, %v; want 2", exported, err)
	}
	// A key the caller put on the query itself is not used.
	forged := app.Query{UserID: me, Thread: &app.ThreadKey{SourceID: "telegram", ThreadID: "chat-b"}}
	if page, err := a.Timeline.Query(ctx, forged); err != nil || page.Total != 5 {
		t.Errorf("a query with a key of its own: total %d, %v; want all 5", page.Total, err)
	}
	// Refused on each of them alike.
	bad := app.Query{UserID: me, ThreadOf: ids["o1"]}
	if _, err := a.Timeline.QueryCollapsed(ctx, bad, app.CollapseRule{}); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("collapsed with somebody else's event = %v", err)
	}
	if _, err := a.Timeline.Histogram(ctx, bad, app.HistogramBySource); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("histogram with somebody else's event = %v", err)
	}
	if err := a.Timeline.Export(ctx, bad, func([]domain.StoredEvent) error { t.Error("emitted"); return nil }); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("export with somebody else's event = %v", err)
	}
}
