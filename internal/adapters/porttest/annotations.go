package porttest

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// RunAnnotations checks app.Annotations and the favourites filter
// (Query.Favourites) against one store, whose Events implements both ports.
func RunAnnotations(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("an annotation is stored, replaced and removed", func(t *testing.T) { annotationsStored(t, newStore) })
	t.Run("the mark and the note change independently", func(t *testing.T) { annotationsMerge(t, newStore) })
	t.Run("only the user's own events can be annotated or read", func(t *testing.T) { annotationsScoped(t, newStore) })
	t.Run("every read narrows to favourites", func(t *testing.T) { annotationsFilter(t, newStore) })
	t.Run("an annotation stays with its event and is deleted with it", func(t *testing.T) { annotationsFollowEvents(t, newStore) })
	t.Run("a deleted user's annotations are gone", func(t *testing.T) { annotationsDeletedWithUser(t, newStore) })
}

// setAnnotation makes a the whole annotation of the event (both parts
// given), at a.UpdatedAt or t0.
func setAnnotation(notes app.Annotations, userID, eventID string, a domain.Annotation) (bool, error) {
	at := a.UpdatedAt
	if at.IsZero() {
		at = t0
	}
	_, ok, err := notes.Annotate(ctx, userID, eventID, app.AnnotationChange{Favourite: &a.Favourite, Note: &a.Note}, at)
	return ok, err
}

// annotationFixture is alice with the reddit events e1…e4 (one a day) on one
// connection and x1 on a second one, and bob with b1.
type annotationFixture struct {
	s          Store
	notes      app.Annotations
	env        Env
	alice, bob string
	main, alt  string
	ids        map[string]string // external id → event id
}

func newAnnotationFixture(t *testing.T, newStore func(t *testing.T) Store) *annotationFixture {
	t.Helper()
	s := newStore(t)
	notes, ok := s.Events.(app.Annotations)
	if !ok {
		t.Fatalf("%T does not implement app.Annotations", s.Events)
	}
	env := EnvFrom(s.Users, s.Accounts, s.Jobs)
	f := &annotationFixture{s: s, notes: notes, env: env, alice: env.NewUser(t), bob: env.NewUser(t), ids: map[string]string{}}
	f.main = env.NewLabeledAccount(t, f.alice, "reddit", "main")
	f.alt = env.NewLabeledAccount(t, f.alice, "reddit", "alt")
	for i, id := range []string{"e1", "e2", "e3", "e4"} {
		f.save(t, f.alice, f.main, id, i+1)
	}
	f.save(t, f.alice, f.alt, "x1", 5)
	f.save(t, f.bob, env.NewLabeledAccount(t, f.bob, "reddit", "main"), "b1", 6)
	return f
}

func (f *annotationFixture) save(t *testing.T, user, account, id string, day int) {
	t.Helper()
	ev := domain.Event{
		SourceID: "reddit", ExternalID: id, Type: "reddit.comment", Category: domain.CategoryContent,
		Title: id, OccurredAt: t0.Add(time.Duration(day) * 24 * time.Hour),
	}
	se, _, err := f.s.Events.Save(ctx, user, account, ev)
	if err != nil {
		t.Fatalf("Save(%s): %v", id, err)
	}
	f.ids[id] = se.ID
}

func (f *annotationFixture) annotate(t *testing.T, user, id string, a domain.Annotation) {
	t.Helper()
	ok, err := setAnnotation(f.notes, user, f.ids[id], a)
	must(t, ok, err, "Annotate("+id+")")
}

// read is the annotations of alice's events as "external id=★ note" lines.
func (f *annotationFixture) read(t *testing.T, user string) string {
	t.Helper()
	var ids []string
	byID := map[string]string{}
	for ext, id := range f.ids {
		ids = append(ids, id)
		byID[id] = ext
	}
	got, err := f.notes.Annotations(ctx, user, append(ids, "not-an-id", "00000000-0000-4000-8000-000000000000"))
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("Annotations returned a nil map")
	}
	var lines []string
	for id, a := range got {
		star := ""
		if a.Favourite {
			star = "★"
		}
		if a.UpdatedAt.IsZero() || a.UpdatedAt.Location() != time.UTC {
			t.Errorf("%s: UpdatedAt = %v", byID[id], a.UpdatedAt)
		}
		lines = append(lines, byID[id]+"="+star+a.Note)
	}
	sort.Strings(lines)
	return fmt.Sprint(lines)
}

func annotationsStored(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	if got := f.read(t, f.alice); got != "[]" {
		t.Fatalf("before anything was added: %s", got)
	}
	f.annotate(t, f.alice, "e1", domain.Annotation{Favourite: true, UpdatedAt: t0})
	f.annotate(t, f.alice, "e2", domain.Annotation{Note: "the trip to Köln — don't forget", UpdatedAt: t0})
	f.annotate(t, f.alice, "x1", domain.Annotation{Favourite: true, Note: "both", UpdatedAt: t0})
	if got, want := f.read(t, f.alice), "[e1=★ e2=the trip to Köln — don't forget x1=★both]"; got != want {
		t.Errorf("annotations = %s; want %s", got, want)
	}
	// Replaced as a whole, not merged.
	later := t0.Add(time.Hour)
	f.annotate(t, f.alice, "x1", domain.Annotation{Note: "only a note now", UpdatedAt: later})
	got, _ := f.notes.Annotations(ctx, f.alice, []string{f.ids["x1"]})
	if a := got[f.ids["x1"]]; a.Favourite || a.Note != "only a note now" || !a.UpdatedAt.Equal(later) {
		t.Errorf("after replacing: %+v", a)
	}
	// An empty one removes it; removing nothing is fine too.
	f.annotate(t, f.alice, "e1", domain.Annotation{})
	f.annotate(t, f.alice, "e3", domain.Annotation{UpdatedAt: later})
	if got, want := f.read(t, f.alice), "[e2=the trip to Köln — don't forget x1=only a note now]"; got != want {
		t.Errorf("after removing = %s; want %s", got, want)
	}
}

func annotationsMerge(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	id := f.ids["e1"]
	yes, no, text, none := true, false, "a note", ""
	later := t0.Add(time.Hour)
	step := func(name string, change app.AnnotationChange, at time.Time, want domain.Annotation) {
		t.Helper()
		got, ok, err := f.notes.Annotate(ctx, f.alice, id, change, at)
		must(t, ok, err, name)
		if got.Favourite != want.Favourite || got.Note != want.Note || !got.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("%s = %+v; want %+v", name, got, want)
		}
		stored, _ := f.notes.Annotations(ctx, f.alice, []string{id})
		if a, has := stored[id]; has != !want.Empty() || a.Favourite != want.Favourite || a.Note != want.Note {
			t.Errorf("%s: stored %+v (present %v); want %+v", name, a, has, want)
		}
	}
	step("the mark alone", app.AnnotationChange{Favourite: &yes}, t0, domain.Annotation{Favourite: true, UpdatedAt: t0})
	step("the note alone keeps the mark", app.AnnotationChange{Note: &text}, later, domain.Annotation{Favourite: true, Note: text, UpdatedAt: later})
	step("the mark off keeps the note", app.AnnotationChange{Favourite: &no}, t0, domain.Annotation{Note: text, UpdatedAt: t0})
	step("no change at all", app.AnnotationChange{}, later, domain.Annotation{Note: text, UpdatedAt: later})
	step("the note removed: nothing is left", app.AnnotationChange{Note: &none}, later, domain.Annotation{})
	step("removing from nothing", app.AnnotationChange{Favourite: &no}, later, domain.Annotation{})
	step("a note on nothing", app.AnnotationChange{Note: &text}, t0, domain.Annotation{Note: text, UpdatedAt: t0})

	// Two changes at once lose nothing of each other.
	const n = 8
	errs := make(chan error, 2*n)
	for i := range n {
		go func() {
			_, _, err := f.notes.Annotate(ctx, f.alice, id, app.AnnotationChange{Favourite: &yes}, later)
			errs <- err
		}()
		go func() {
			note := fmt.Sprintf("note %d", i)
			_, _, err := f.notes.Annotate(ctx, f.alice, id, app.AnnotationChange{Note: &note}, later)
			errs <- err
		}()
	}
	for range 2 * n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	stored, _ := f.notes.Annotations(ctx, f.alice, []string{id})
	if a := stored[id]; !a.Favourite || !strings.HasPrefix(a.Note, "note ") {
		t.Errorf("after concurrent changes: %+v; want the mark and one of the notes", a)
	}
}

func annotationsScoped(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	f.annotate(t, f.alice, "e1", domain.Annotation{Favourite: true, UpdatedAt: t0})
	note := domain.Annotation{Note: "mine now", UpdatedAt: t0}
	for name, c := range map[string][2]string{
		"another user's event": {f.bob, f.ids["e1"]},
		"an event of nobody":   {f.alice, "00000000-0000-4000-8000-000000000000"},
		"what is no event id":  {f.alice, "not-an-id"},
		"a user who is nobody": {"00000000-0000-4000-8000-000000000000", f.ids["e1"]},
		"what is no user id":   {"not-an-id", f.ids["e1"]},
		"removing another's":   {f.bob, f.ids["e1"]},
	} {
		a := note
		if name == "removing another's" {
			a = domain.Annotation{}
		}
		ok, err := setAnnotation(f.notes, c[0], c[1], a)
		mustNot(t, ok, err, "Annotate("+name+")")
	}
	if got := f.read(t, f.alice); got != "[e1=★]" {
		t.Errorf("alice's annotations after bob tried = %s", got)
	}
	if got := f.read(t, f.bob); got != "[]" {
		t.Errorf("bob reads alice's annotations: %s", got)
	}
	// Bob's own mark is not alice's favourite.
	f.annotate(t, f.bob, "b1", domain.Annotation{Favourite: true, UpdatedAt: t0})
	page, err := f.s.Events.Timeline(ctx, app.Query{UserID: f.alice, Favourites: true, Limit: 50})
	if err != nil || len(page.Events) != 1 || page.Events[0].ExternalID != "e1" {
		t.Errorf("alice's favourites = %v, %v; want e1", titles(page.Events), err)
	}
}

func titles(evs []domain.StoredEvent) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.ExternalID
	}
	return out
}

// favourites is the external ids of q's page as the store returns them.
func (f *annotationFixture) favourites(t *testing.T, q app.Query) (string, app.Page) {
	t.Helper()
	q.UserID, q.Favourites = f.alice, true
	if q.Limit == 0 {
		q.Limit = 50
	}
	page, err := f.s.Events.Timeline(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(titles(page.Events)), page
}

func annotationsFilter(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	for _, id := range []string{"e1", "e3", "x1"} {
		f.annotate(t, f.alice, id, domain.Annotation{Favourite: true, UpdatedAt: t0})
	}
	f.annotate(t, f.alice, "e2", domain.Annotation{Note: "a note is no favourite", UpdatedAt: t0})

	got, page := f.favourites(t, app.Query{Limit: 2})
	if got != "[x1 e3]" || page.Total != 3 || page.NextCursor == "" {
		t.Fatalf("first page = %s, total %d, cursor %q", got, page.Total, page.NextCursor)
	}
	if len(page.Facets.Sources) != 1 || page.Facets.Sources[0].Count != 3 {
		t.Errorf("facets count other events: %+v", page.Facets.Sources)
	}
	if got, _ := f.favourites(t, app.Query{Limit: 2, Cursor: page.NextCursor}); got != "[e1]" {
		t.Errorf("second page = %s", got)
	}
	// Together with another filter.
	if got, _ := f.favourites(t, app.Query{Accounts: []string{f.alt}}); got != "[x1]" {
		t.Errorf("favourites of one connection = %s", got)
	}
	f.otherReads(t)
	// Unmarked: out of the filter at once.
	f.annotate(t, f.alice, "e3", domain.Annotation{})
	if got, _ := f.favourites(t, app.Query{}); got != "[x1 e1]" {
		t.Errorf("after unmarking = %s", got)
	}
}

// otherReads checks the histogram and the collapsed timeline of the three
// favourites.
func (f *annotationFixture) otherReads(t *testing.T) {
	t.Helper()
	hist, err := f.s.Events.Histogram(ctx, app.Query{UserID: f.alice, Favourites: true})
	if err != nil || len(hist) != 3 {
		t.Errorf("histogram = %+v, %v; want three days", hist, err)
	}
	col, err := f.s.Events.Collapsed(ctx, app.Query{UserID: f.alice, Favourites: true, Limit: 50}, app.CollapseRule{Gap: 365 * 24 * time.Hour})
	if err != nil || col.Total != 3 {
		t.Errorf("collapsed total = %d, %v; want 3", col.Total, err)
	}
}

// imported is the event the re-import case imports again and again.
var imported = domain.Event{SourceID: "reddit", ExternalID: "imported", Type: "reddit.comment", Category: domain.CategoryContent, Title: "imported", OccurredAt: t0}

// importOnce imports that event into account as a run of job ("" = a new
// job) and returns the job and the event's id.
func (f *annotationFixture) importOnce(t *testing.T, account, job, run string) (string, string) {
	t.Helper()
	if job == "" {
		job = f.env.NewJob(t, f.alice)
	}
	if _, err := f.s.Events.SaveBatch(ctx, f.alice, account, app.ImportRun{JobID: job, RunID: run}, []domain.Event{imported}); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Events.Timeline(ctx, app.Query{UserID: f.alice, Accounts: []string{account}, Search: "imported", Limit: 50})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("the imported event: %d found, %v", len(page.Events), err)
	}
	return job, page.Events[0].ID
}

// kept reports whether the event with that id carries the annotation the
// case put on it.
func (f *annotationFixture) kept(t *testing.T, id string) bool {
	t.Helper()
	got, err := f.notes.Annotations(ctx, f.alice, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	return got[id].Favourite && got[id].Note == "keep"
}

func annotationsFollowEvents(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	job, first := f.importOnce(t, f.main, "", "run-1")
	ok, err := setAnnotation(f.notes, f.alice, first, domain.Annotation{Favourite: true, Note: "keep", UpdatedAt: t0})
	must(t, ok, err, "Annotate")

	// The same export again: the event is updated in place and keeps it.
	if _, again := f.importOnce(t, f.main, job, "run-2"); again != first || !f.kept(t, again) {
		t.Errorf("after a second run: id %s (was %s), kept %v", again, first, f.kept(t, again))
	}
	// The same external id on another connection is another event.
	if _, twin := f.importOnce(t, f.alt, "", "run-x"); f.kept(t, twin) {
		t.Error("the same external id on another connection has the annotation too")
	}
	// The import deleted: the annotation is deleted, not hidden — importing
	// the export again does not bring it back.
	if _, err := f.s.Events.DeleteByImport(ctx, f.alice, job); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.favourites(t, app.Query{}); got != "[]" {
		t.Errorf("favourites after the delete = %s", got)
	}
	job, again := f.importOnce(t, f.main, "", "run-3")
	if f.kept(t, again) || f.kept(t, first) {
		t.Error("an annotation came back with a new import of a deleted event")
	}
	// A run that no longer contains the event sweeps the annotation with it.
	ok, err = setAnnotation(f.notes, f.alice, again, domain.Annotation{Favourite: true, Note: "keep", UpdatedAt: t0})
	must(t, ok, err, "Annotate")
	if _, err := f.s.Events.SweepImport(ctx, f.alice, app.ImportRun{JobID: job, RunID: "run-4"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.favourites(t, app.Query{}); got != "[]" || f.kept(t, again) {
		t.Errorf("after the sweep: favourites %s", got)
	}
}

func annotationsDeletedWithUser(t *testing.T, newStore func(t *testing.T) Store) {
	f := newAnnotationFixture(t, newStore)
	f.annotate(t, f.alice, "e1", domain.Annotation{Favourite: true, UpdatedAt: t0})
	f.annotate(t, f.bob, "b1", domain.Annotation{Note: "bob's", UpdatedAt: t0})
	if err := f.s.Users.Delete(ctx, f.alice); err != nil {
		t.Fatal(err)
	}
	ok, err := setAnnotation(f.notes, f.alice, f.ids["e1"], domain.Annotation{Favourite: true, UpdatedAt: t0})
	mustNot(t, ok, err, "Annotate(for a deleted user)")
	if got := f.read(t, f.alice); got != "[]" {
		t.Errorf("a deleted user's annotations: %s", got)
	}
	if got := f.read(t, f.bob); got != "[b1=bob's]" {
		t.Errorf("bob's annotations after alice was deleted: %s", got)
	}
}
