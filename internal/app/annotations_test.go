package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// annotateBoth sets the mark and the note together.
func annotateBoth(ctx context.Context, a *app.App, userID, eventID string, favourite bool, note string) (domain.Annotation, error) {
	return a.Timeline.Annotate(ctx, userID, eventID, app.AnnotationChange{Favourite: &favourite, Note: &note})
}

// eventsOnly is an EventRepository that is nothing else.
type eventsOnly struct{ app.EventRepository }

func TestAnnotateAndTheReadsThatShowIt(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.FixedZone("x", 7200))
	a := app.New(app.Deps{Users: store.Users, Accounts: store.Accounts, Events: store.Events, Clock: func() time.Time { return now }})
	u, err := store.Users.Create(ctx, "me@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.Accounts.Ensure(ctx, u.ID, "reddit", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for i, id := range []string{"a", "b", "c"} {
		se, _, err := store.Events.Save(ctx, u.ID, acc, domain.Event{
			SourceID: "reddit", ExternalID: id, Type: "reddit.comment", Category: domain.CategoryContent,
			Title: id, OccurredAt: time.Date(2020, 1, 1+i, 0, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = se.ID
	}

	got, err := annotateBoth(ctx, a, u.ID, ids["a"], true, "  first \n")
	if err != nil || !got.Favourite || got.Note != "first" || !got.UpdatedAt.Equal(now) || got.UpdatedAt.Location() != time.UTC {
		t.Fatalf("Annotate = %+v, %v", got, err)
	}
	if _, err := annotateBoth(ctx, a, u.ID, ids["b"], false, "second"); err != nil {
		t.Fatal(err)
	}

	// Every read of events carries them.
	show := func(evs []domain.StoredEvent) string {
		var out []string
		for _, e := range evs {
			star := ""
			if e.Annotation.Favourite {
				star = "*"
			}
			out = append(out, e.ExternalID+"="+star+e.Annotation.Note)
		}
		return strings.Join(out, " ")
	}
	const want = "c= b=second a=*first"
	page, err := a.Timeline.Query(ctx, app.Query{UserID: u.ID})
	if err != nil || show(page.Events) != want {
		t.Errorf("Query = %q, %v; want %q", show(page.Events), err, want)
	}
	col, err := a.Timeline.QueryCollapsed(ctx, app.Query{UserID: u.ID}, app.DefaultCollapseRule())
	var shown []domain.StoredEvent
	for _, it := range col.Items {
		if it.Event != nil {
			shown = append(shown, *it.Event)
		}
	}
	if err != nil || show(shown) != want {
		t.Errorf("QueryCollapsed = %q, %v; want %q", show(shown), err, want)
	}
	var exported []domain.StoredEvent
	if err := a.Timeline.Export(ctx, app.Query{UserID: u.ID}, func(evs []domain.StoredEvent) error {
		exported = append(exported, evs...)
		return nil
	}); err != nil || show(exported) != want {
		t.Errorf("Export = %q, %v; want %q", show(exported), err, want)
	}
	one, err := a.Timeline.Event(ctx, u.ID, ids["a"])
	if err != nil || !one.Annotation.Favourite || one.Annotation.Note != "first" {
		t.Errorf("Event = %+v, %v", one.Annotation, err)
	}
	fav, err := a.Timeline.Query(ctx, app.Query{UserID: u.ID, Favourites: true})
	if err != nil || show(fav.Events) != "a=*first" || fav.Total != 1 {
		t.Errorf("favourites = %q (total %d), %v", show(fav.Events), fav.Total, err)
	}

	// Each part alone leaves the other as it is, whatever the caller knew.
	yes, text := true, "  third "
	if got, err := a.Timeline.Annotate(ctx, u.ID, ids["b"], app.AnnotationChange{Favourite: &yes}); err != nil || !got.Favourite || got.Note != "second" {
		t.Errorf("the mark alone = %+v, %v; want the note kept", got, err)
	}
	if got, err := a.Timeline.Annotate(ctx, u.ID, ids["b"], app.AnnotationChange{Note: &text}); err != nil || !got.Favourite || got.Note != "third" {
		t.Errorf("the note alone = %+v, %v; want the mark kept", got, err)
	}
	if _, err := a.Timeline.Annotate(ctx, u.ID, ids["b"], app.AnnotationChange{}); !errors.Is(err, app.ErrNoAnnotationChange) {
		t.Errorf("no change = %v; want ErrNoAnnotationChange", err)
	}
	no, back := false, "second"
	if _, err := a.Timeline.Annotate(ctx, u.ID, ids["b"], app.AnnotationChange{Favourite: &no, Note: &back}); err != nil {
		t.Fatal(err)
	}

	// Refused before the store is asked.
	for name, note := range map[string]string{
		"too long":      strings.Repeat("x", app.MaxNoteBytes+1),
		"not UTF-8":     "a\xffb",
		"with a NUL":    "a\x00b",
		"too long in ä": strings.Repeat("ä", app.MaxNoteBytes/2+1),
	} {
		if _, err := annotateBoth(ctx, a, u.ID, ids["a"], true, note); !errors.Is(err, app.ErrBadNote) {
			t.Errorf("a note %s = %v; want ErrBadNote", name, err)
		}
	}
	if _, err := annotateBoth(ctx, a, u.ID, ids["c"], false, strings.Repeat("x", app.MaxNoteBytes)+"  "); err != nil {
		t.Errorf("a note of the limit plus white space = %v", err)
	}
	other, _ := store.Users.Create(ctx, "other@example.com", "hash")
	for name, c := range map[string][2]string{"another user": {other.ID, ids["a"]}, "an unknown event": {u.ID, "nope"}} {
		if _, err := annotateBoth(ctx, a, c[0], c[1], true, "x"); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("Annotate by %s = %v; want ErrNotFound", name, err)
		}
	}
	// Cleared: nothing, with no time.
	cleared, err := annotateBoth(ctx, a, u.ID, ids["a"], false, " ")
	if err != nil || !cleared.Empty() || !cleared.UpdatedAt.IsZero() {
		t.Errorf("clearing = %+v, %v", cleared, err)
	}
	if one, _ := a.Timeline.Event(ctx, u.ID, ids["a"]); !one.Annotation.Empty() {
		t.Errorf("after clearing: %+v", one.Annotation)
	}
}

func TestAnnotationsAreOffWithoutAStoreForThem(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	a := app.New(app.Deps{Users: store.Users, Accounts: store.Accounts, Events: eventsOnly{store.Events}})
	if _, err := annotateBoth(ctx, a, "u", "e", true, ""); !errors.Is(err, app.ErrAnnotationsUnavailable) {
		t.Errorf("Annotate = %v; want ErrAnnotationsUnavailable", err)
	}
	if _, err := a.Timeline.Query(ctx, app.Query{UserID: "u"}); err != nil {
		t.Errorf("Query without annotations = %v", err)
	}
}
