package porttest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// RunConnectionRename checks Accounts.Rename against one store: the import
// jobs it takes along are another port's rows.
func RunConnectionRename(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("what cannot be renamed stays as it is", func(t *testing.T) { connectionRenameRefused(t, newStore) })
	t.Run("a connection keeps its id and its events", func(t *testing.T) { connectionRenamed(t, newStore) })
	t.Run("its import jobs get the label too", func(t *testing.T) { connectionRenameJobs(t, newStore) })
	t.Run("not while one of its imports is queued or running", func(t *testing.T) { connectionRenameBusy(t, newStore) })
	t.Run("a taken label is said before a running import", func(t *testing.T) { connectionRenameBusyAndTaken(t, newStore) })
}

// labels are the user's connections as "source/label=events".
func labels(t *testing.T, s Store, user string) string {
	t.Helper()
	got, err := s.Accounts.List(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, a := range got {
		lines = append(lines, fmt.Sprintf("%s/%s=%d", a.Source, a.Label, a.Events))
	}
	return fmt.Sprint(lines)
}

func connectionRenameRefused(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	before := "[reddit/alt=1 reddit/main=3 spotify/default=0]"
	// Nothing of these changes anything.
	for name, c := range map[string]struct {
		user, id, label string
		ok              bool
		err             error
	}{
		"another user's connection": {f.bob, f.main, "mine now", false, nil},
		"an id nobody has":          {f.alice, unknownID, "x", false, nil},
		"no id at all":              {f.alice, malformedID, "x", false, nil},
		"a user that is no id":      {malformedID, f.main, "x", false, nil},
		"a label of the source":     {f.alice, f.main, "alt", false, app.ErrLabelTaken},
		"the label it has":          {f.alice, f.main, "main", true, nil},
	} {
		ok, err := f.s.Accounts.Rename(ctx, c.user, c.id, c.label)
		if ok != c.ok || !errors.Is(err, c.err) {
			t.Errorf("%s: Rename = %v, %v; want %v, %v", name, ok, err, c.ok, c.err)
		}
	}
	if got := labels(t, f.s, f.alice); got != before {
		t.Fatalf("after refused renames: %s; want %s", got, before)
	}
	if got := labels(t, f.s, f.bob); got != "[reddit/main=1]" {
		t.Fatalf("bob after refused renames: %s", got)
	}
}

func connectionRenamed(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	// The label of another source's connection is free; so is one that
	// another user has.
	if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.empty, "main"); !ok || err != nil {
		t.Fatalf("Rename(spotify → main) = %v, %v", ok, err)
	}
	if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.main, "work"); !ok || err != nil {
		t.Fatalf("Rename(main → work) = %v, %v", ok, err)
	}
	if got, want := labels(t, f.s, f.alice), "[reddit/alt=1 reddit/work=3 spotify/main=0]"; got != want {
		t.Fatalf("after the renames: %s; want %s", got, want)
	}
	if got := labels(t, f.s, f.bob); got != "[reddit/main=1]" {
		t.Errorf("bob after alice's renames: %s", got)
	}
	// The id, and with it the events, stay; the new label finds it, the old
	// one is a new connection.
	if id, err := f.s.Accounts.Ensure(ctx, f.alice, "reddit", "work"); err != nil || id != f.main {
		t.Errorf("Ensure(work) = %q, %v; want the renamed connection %q", id, err, f.main)
	}
	if id, err := f.s.Accounts.Ensure(ctx, f.alice, "reddit", "main"); err != nil || id == f.main || id == f.alt {
		t.Errorf("Ensure(main) after the rename = %q, %v; want a new connection", id, err)
	}
}

// connectionJob creates a job of the user under a label, in the status given.
func connectionJob(t *testing.T, s Store, user, source, label string, status domain.JobStatus) string {
	t.Helper()
	j, err := s.Jobs.Create(ctx, domain.ImportJob{UserID: user, Source: source, Label: label, Status: status})
	if err != nil {
		t.Fatal(err)
	}
	return j.ID
}

// jobLabels are the labels of the jobs given, in that order.
func jobLabels(t *testing.T, s Store, user string, ids ...string) string {
	t.Helper()
	var out []string
	for _, id := range ids {
		j, ok, err := s.Jobs.Get(ctx, user, id)
		if err != nil || !ok {
			t.Fatalf("Get(%s) = %v, %v", id, ok, err)
		}
		out = append(out, j.Label)
	}
	return fmt.Sprint(out)
}

func connectionRenameJobs(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	done := connectionJob(t, f.s, f.alice, "reddit", "main", domain.JobDone)
	failed := connectionJob(t, f.s, f.alice, "reddit", "main", domain.JobError)
	other := connectionJob(t, f.s, f.alice, "reddit", "alt", domain.JobDone)
	otherSource := connectionJob(t, f.s, f.alice, "spotify", "main", domain.JobDone)
	bobs := connectionJob(t, f.s, f.bob, "reddit", "main", domain.JobDone)
	if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.main, "work"); !ok || err != nil {
		t.Fatalf("Rename = %v, %v", ok, err)
	}
	if got, want := jobLabels(t, f.s, f.alice, done, failed, other, otherSource), "[work work alt main]"; got != want {
		t.Errorf("alice's job labels = %s; want %s", got, want)
	}
	if got := jobLabels(t, f.s, f.bob, bobs); got != "[main]" {
		t.Errorf("bob's job label = %s; want it untouched", got)
	}
	// A reprocessed job resolves its label: it must land where it did before.
	j, _, err := f.s.Jobs.Get(ctx, f.alice, done)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := f.s.Accounts.Ensure(ctx, j.UserID, j.Source, j.Label); err != nil || id != f.main {
		t.Errorf("the job's connection after the rename = %q, %v; want %q", id, err, f.main)
	}

	// A job without a label went into "default".
	unlabelled := connectionJob(t, f.s, f.alice, "spotify", "", domain.JobDone)
	if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.empty, "phone"); !ok || err != nil {
		t.Fatalf("Rename(default) = %v, %v", ok, err)
	}
	if got := jobLabels(t, f.s, f.alice, unlabelled, otherSource); got != "[phone main]" {
		t.Errorf("job labels after renaming default = %s; want [phone main]", got)
	}
}

func connectionRenameBusy(t *testing.T, newStore func(t *testing.T) Store) {
	for _, status := range []domain.JobStatus{domain.JobQueued, domain.JobRunning} {
		f := newConnectionFixture(t, newStore)
		done := connectionJob(t, f.s, f.alice, "reddit", "main", domain.JobDone)
		active := connectionJob(t, f.s, f.alice, "reddit", "main", status)
		if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.main, "work"); ok || !errors.Is(err, app.ErrJobBusy) {
			t.Fatalf("%s: Rename = %v, %v; want ErrJobBusy", status, ok, err)
		}
		if got, want := labels(t, f.s, f.alice), "[reddit/alt=1 reddit/main=3 spotify/default=0]"; got != want {
			t.Errorf("%s: connections after the refusal = %s; want %s", status, got, want)
		}
		if got := jobLabels(t, f.s, f.alice, done, active); got != "[main main]" {
			t.Errorf("%s: job labels after the refusal = %s", status, got)
		}
		// Another connection's import, and another user's, are in nobody's way.
		if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.alt, "second"); !ok || err != nil {
			t.Errorf("%s: Rename of another connection = %v, %v", status, ok, err)
		}
		if ok, err := f.s.Accounts.Rename(ctx, f.bob, f.bobMain, "work"); !ok || err != nil {
			t.Errorf("%s: Rename of another user's connection = %v, %v", status, ok, err)
		}
	}
}

// A taken label is said first: waiting for the import would not help.
func connectionRenameBusyAndTaken(t *testing.T, newStore func(t *testing.T) Store) {
	f := newConnectionFixture(t, newStore)
	connectionJob(t, f.s, f.alice, "reddit", "main", domain.JobRunning)
	if ok, err := f.s.Accounts.Rename(ctx, f.alice, f.main, "alt"); ok || !errors.Is(err, app.ErrLabelTaken) {
		t.Errorf("Rename to a taken label during an import = %v, %v; want ErrLabelTaken", ok, err)
	}
}
