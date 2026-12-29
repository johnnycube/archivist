package porttest

import (
	"fmt"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// RunTags checks the tags of annotations against one store: Annotate's tag
// part, Annotations.Tags and the filter Query.Tags.
func RunTags(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("tags are a set that is replaced, beside the mark and the note", func(t *testing.T) { tagsStored(t, newStore) })
	t.Run("a user's tags are counted, and only their own", func(t *testing.T) { tagsListed(t, newStore) })
	t.Run("every read narrows to tags", func(t *testing.T) { tagsFilter(t, newStore) })
	t.Run("tags go with their event", func(t *testing.T) { tagsFollowEvents(t, newStore) })
}

func (f *annotationFixture) tag(t *testing.T, user, id string, tags ...string) domain.Annotation {
	t.Helper()
	a, ok, err := f.notes.Annotate(ctx, user, f.ids[id], app.AnnotationChange{Tags: &tags}, t0)
	must(t, ok, err, "Annotate("+id+", tags)")
	return a
}

func (f *annotationFixture) tags(t *testing.T, user string) string {
	t.Helper()
	list, err := f.notes.Tags(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if list == nil {
		t.Fatal("Tags returned nil")
	}
	return fmt.Sprint(list)
}

func tagsStored(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	id := f.ids["e1"]
	stored := func() domain.Annotation {
		t.Helper()
		got, err := f.notes.Annotations(ctx, f.alice, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		return got[id]
	}
	// Returned and stored sorted, whatever order they came in.
	if a := f.tag(t, f.alice, "e1", "travel", "books", "ärger"); fmt.Sprint(a.Tags) != "[books travel ärger]" || !a.UpdatedAt.Equal(t0) {
		t.Errorf("Annotate = %+v", a)
	}
	if a := stored(); fmt.Sprint(a.Tags) != "[books travel ärger]" || a.Favourite || a.Note != "" {
		t.Errorf("stored = %+v", a)
	}
	// The other parts leave the tags alone, and the tags leave them alone.
	yes, note := true, "a note"
	a, ok, err := f.notes.Annotate(ctx, f.alice, id, app.AnnotationChange{Favourite: &yes, Note: &note}, t0)
	must(t, ok, err, "Annotate")
	if fmt.Sprint(a.Tags) != "[books travel ärger]" || !a.Favourite || a.Note != note {
		t.Errorf("after the mark and the note = %+v", a)
	}
	if a := f.tag(t, f.alice, "e1", "books"); fmt.Sprint(a.Tags) != "[books]" || !a.Favourite || a.Note != note {
		t.Errorf("after replacing the tags = %+v", a)
	}
	// No tags: the rest of the annotation stays.
	if a := f.tag(t, f.alice, "e1"); len(a.Tags) != 0 || !a.Favourite || a.Note != note {
		t.Errorf("after removing the tags = %+v", a)
	}
	if a := stored(); len(a.Tags) != 0 || !a.Favourite {
		t.Errorf("stored after removing the tags = %+v", a)
	}
	tagsAloneAndGone(t, f)
}

// tagsAloneAndGone: tags alone keep the annotation; without them nothing is
// left; another user cannot tag the event.
func tagsAloneAndGone(t *testing.T, f *annotationFixture) {
	t.Helper()
	id := f.ids["e1"]
	no, none := false, ""
	f.tag(t, f.alice, "e1", "books")
	a, ok, err := f.notes.Annotate(ctx, f.alice, id, app.AnnotationChange{Favourite: &no, Note: &none}, t0)
	must(t, ok, err, "Annotate")
	if fmt.Sprint(a.Tags) != "[books]" || a.Empty() {
		t.Errorf("only tags left = %+v", a)
	}
	if a := f.tag(t, f.alice, "e1"); !a.Empty() || !a.UpdatedAt.IsZero() {
		t.Errorf("nothing left = %+v", a)
	}
	if got, _ := f.notes.Annotations(ctx, f.alice, []string{id}); len(got) != 0 {
		t.Errorf("an empty annotation is stored: %+v", got)
	}
	// Another user's event cannot be tagged.
	tags := []string{"mine"}
	_, ok, err = f.notes.Annotate(ctx, f.bob, id, app.AnnotationChange{Tags: &tags}, t0)
	mustNot(t, ok, err, "Annotate(another user's event)")
	if got := f.tags(t, f.alice); got != "[]" {
		t.Errorf("alice's tags after bob tried = %s", got)
	}
}

func tagsListed(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	if got := f.tags(t, f.alice); got != "[]" {
		t.Errorf("no tags = %s", got)
	}
	f.tag(t, f.alice, "e1", "books", "travel")
	f.tag(t, f.alice, "e2", "books")
	f.tag(t, f.alice, "x1", "books", "Zebra's \"quote\" % _ \\")
	f.tag(t, f.bob, "b1", "books", "bob's")
	if got := f.tags(t, f.alice); got != `[{Zebra's "quote" % _ \ 1} {books 3} {travel 1}]` {
		t.Errorf("alice's tags = %s", got)
	}
	if got := f.tags(t, f.bob); got != "[{bob's 1} {books 1}]" {
		t.Errorf("bob's tags = %s", got)
	}
	for _, nobody := range []string{"00000000-0000-4000-8000-000000000000", "not-an-id"} {
		if got := f.tags(t, nobody); got != "[]" {
			t.Errorf("tags of %q = %s", nobody, got)
		}
	}
}

func tagsFilter(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	f.tag(t, f.alice, "e1", "books", "travel")
	f.tag(t, f.alice, "e3", "travel")
	f.tag(t, f.alice, "x1", "books")
	f.annotate(t, f.alice, "e2", domain.Annotation{Favourite: true})
	f.annotate(t, f.alice, "x1", domain.Annotation{Favourite: true}) // setAnnotation leaves the tags
	f.tag(t, f.bob, "b1", "books")
	titles := func(user string, q app.Query) string {
		t.Helper()
		q.UserID, q.Limit = user, 50
		page, err := f.s.Events.Timeline(ctx, q)
		if err != nil {
			t.Fatalf("Timeline(%v): %v", q.Tags, err)
		}
		out := []string{}
		for _, e := range page.Events {
			out = append(out, e.Title)
		}
		if page.Total != len(out) {
			t.Errorf("Timeline(%v): total %d, %d events", q.Tags, page.Total, len(out))
		}
		return fmt.Sprint(out)
	}
	for _, tc := range []struct {
		name string
		user string
		q    app.Query
		want string
	}{
		{"one tag", f.alice, app.Query{Tags: []string{"books"}}, "[x1 e1]"},
		{"another", f.alice, app.Query{Tags: []string{"travel"}}, "[e3 e1]"},
		{"either of two", f.alice, app.Query{Tags: []string{"books", "travel"}}, "[x1 e3 e1]"},
		{"a tag nothing has", f.alice, app.Query{Tags: []string{"nope"}}, "[]"},
		{"a tag is compared whole", f.alice, app.Query{Tags: []string{"book"}}, "[]"},
		{"a pattern is not matched", f.alice, app.Query{Tags: []string{"b%"}}, "[]"},
		{"with the favourites", f.alice, app.Query{Tags: []string{"books"}, Favourites: true}, "[x1]"},
		{"with a connection", f.alice, app.Query{Tags: []string{"books"}, Accounts: []string{f.main}}, "[e1]"},
		{"with a date", f.alice, app.Query{Tags: []string{"travel"}, From: t0.Add(60 * time.Hour)}, "[e3]"},
		{"with a search", f.alice, app.Query{Tags: []string{"travel"}, Search: "e3"}, "[e3]"},
		{"bob's own", f.bob, app.Query{Tags: []string{"books"}}, "[b1]"},
		{"bob does not see alice's", f.bob, app.Query{Tags: []string{"travel"}}, "[]"},
	} {
		if got := titles(tc.user, tc.q); got != tc.want {
			t.Errorf("%s: %s; want %s", tc.name, got, tc.want)
		}
	}
	tagsOtherReads(t, f)
}

// tagsOtherReads: the filter holds on every other read of the events.
func tagsOtherReads(t *testing.T, f *annotationFixture) {
	t.Helper()
	q := app.Query{UserID: f.alice, Tags: []string{"books", "travel"}}
	if n, total := f.collapsedCount(t, q); n != 3 || total != 3 {
		t.Errorf("collapsed: %d events in the items, total %d; want 3", n, total)
	}
	if n := histogramCount(t, f.s, q, false); n != 3 {
		t.Errorf("histogram counts %d; want 3", n)
	}
	if n := histogramCount(t, f.s, q, true); n != 3 {
		t.Errorf("category histogram counts %d; want 3", n)
	}
	// A later page keeps the filter.
	q.Limit = 2
	first, err := f.s.Events.Timeline(ctx, q)
	if err != nil || len(first.Events) != 2 || first.NextCursor == "" {
		t.Fatalf("first page = %d events, cursor %q, %v", len(first.Events), first.NextCursor, err)
	}
	q.Cursor = first.NextCursor
	if next, err := f.s.Events.Timeline(ctx, q); err != nil || len(next.Events) != 1 || next.Events[0].Title != "e1" {
		t.Fatalf("second page = %+v, %v; want e1 alone", next.Events, err)
	}
}

func (f *annotationFixture) collapsedCount(t *testing.T, q app.Query) (n, total int) {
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

// histogramCount is how many events the histogram of q counts.
func histogramCount(t *testing.T, s Store, q app.Query, byCategory bool) int {
	t.Helper()
	var (
		buckets []app.HistogramBucket
		err     error
	)
	if byCategory {
		buckets, err = s.Events.HistogramByCategory(ctx, q)
	} else {
		buckets, err = s.Events.Histogram(ctx, q)
	}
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

func tagsFollowEvents(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	job, first := f.importOnce(t, f.main, "", "run-1")
	tags := []string{"keep"}
	_, ok, err := f.notes.Annotate(ctx, f.alice, first, app.AnnotationChange{Tags: &tags}, t0)
	must(t, ok, err, "Annotate")
	// The same export again keeps them.
	if _, again := f.importOnce(t, f.main, job, "run-2"); again != first || f.tags(t, f.alice) != "[{keep 1}]" {
		t.Errorf("after a second run: id %s (was %s), tags %s", again, first, f.tags(t, f.alice))
	}
	// The import deleted: the tag is gone from the list, not counted as 0.
	if _, err := f.s.Events.DeleteByImport(ctx, f.alice, job); err != nil {
		t.Fatal(err)
	}
	if got := f.tags(t, f.alice); got != "[]" {
		t.Errorf("tags after the import was deleted = %s", got)
	}
}
