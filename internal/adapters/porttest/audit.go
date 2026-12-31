package porttest

import (
	"fmt"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// AuditStore is RunAuditLog's factory: a fresh, empty audit log, the Env its
// users come from, and a way to delete one of those users.
type AuditStore = func(t *testing.T) (log app.AuditLog, env Env, deleteUser func(t *testing.T, userID string))

// RunAuditLog checks an app.AuditLog implementation.
func RunAuditLog(t *testing.T, newStore AuditStore) {
	t.Run("entries are listed newest first, per user", func(t *testing.T) { auditListsPerUser(t, newStore) })
	t.Run("only the newest AuditKeep entries of a user survive", func(t *testing.T) { auditIsBounded(t, newStore) })
	t.Run("entries go with the user and none is kept for a user that is gone", func(t *testing.T) { auditFollowsUser(t, newStore) })
}

func record(t *testing.T, log app.AuditLog, e app.AuditEntry) {
	t.Helper()
	if err := log.Record(ctx, e); err != nil {
		t.Fatalf("Record(%+v): %v", e, err)
	}
}

func listAudit(t *testing.T, log app.AuditLog, userID string, limit int) []app.AuditEntry {
	t.Helper()
	got, err := log.List(ctx, userID, limit)
	if err != nil {
		t.Fatalf("List(%s): %v", userID, err)
	}
	return got
}

func auditListsPerUser(t *testing.T, newStore AuditStore) {
	log, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	full := app.AuditEntry{
		UserID: alice, At: t0.Add(time.Minute), Action: app.AuditLoggedInProvider,
		Detail: "idp", IP: "2001:db8::1", Client: "Firefox on Linux",
	}
	record(t, log, app.AuditEntry{UserID: alice, At: t0, Action: app.AuditSignedUp})
	record(t, log, full)
	// Two entries of one instant keep the order they were recorded in.
	record(t, log, app.AuditEntry{UserID: alice, At: t0.Add(2 * time.Minute), Action: app.AuditPasswordChanged})
	record(t, log, app.AuditEntry{UserID: alice, At: t0.Add(2 * time.Minute), Action: app.AuditLoggedIn})
	record(t, log, app.AuditEntry{UserID: bob, At: t0.Add(time.Hour), Action: app.AuditLoggedIn, IP: "192.0.2.7"})

	got := listAudit(t, log, alice, 0)
	var actions []string
	for _, e := range got {
		actions = append(actions, e.Action)
		if e.UserID != alice {
			t.Errorf("entry of %s in alice's list", e.UserID)
		}
	}
	want := []string{app.AuditLoggedIn, app.AuditPasswordChanged, app.AuditLoggedInProvider, app.AuditSignedUp}
	if fmt.Sprint(actions) != fmt.Sprint(want) {
		t.Fatalf("alice's actions = %v; want %v", actions, want)
	}
	if e := got[2]; e.Detail != full.Detail || e.IP != full.IP || e.Client != full.Client || !e.At.Equal(full.At) {
		t.Errorf("entry read back = %+v; want %+v", e, full)
	}
	if got := listAudit(t, log, alice, 2); len(got) != 2 || got[0].Action != app.AuditLoggedIn {
		t.Errorf("List(limit 2) = %+v; want the two newest", got)
	}
	if got := listAudit(t, log, bob, 0); len(got) != 1 || got[0].IP != "192.0.2.7" {
		t.Errorf("bob's entries = %+v", got)
	}
	for _, id := range []string{unknownID, malformedID, ""} {
		if got := listAudit(t, log, id, 0); len(got) != 0 {
			t.Errorf("List(%q) = %+v; want none", id, got)
		}
	}
}

func auditIsBounded(t *testing.T, newStore AuditStore) {
	log, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	record(t, log, app.AuditEntry{UserID: bob, At: t0, Action: app.AuditSignedUp})
	const extra = 7
	for i := range app.AuditKeep + extra {
		record(t, log, app.AuditEntry{UserID: alice, At: t0.Add(time.Duration(i) * time.Second), Action: app.AuditLoggedIn, Detail: fmt.Sprint(i)})
	}
	// List is capped, so walk the bound from both ends: the newest are there...
	got := listAudit(t, log, alice, app.AuditListMax+50)
	if len(got) != app.AuditListMax || got[0].Detail != fmt.Sprint(app.AuditKeep+extra-1) {
		t.Fatalf("List = %d entries, newest %q; want %d and the last one recorded", len(got), got[0].Detail, app.AuditListMax)
	}
	// ...and the entry just recorded stays even when it is older than all
	// the others (a clock that stepped back): the oldest of the others goes.
	record(t, log, app.AuditEntry{UserID: alice, At: t0.Add(-time.Hour), Action: app.AuditSignedUp})
	record(t, log, app.AuditEntry{UserID: alice, At: t0.Add(24 * time.Hour), Action: app.AuditPasswordChanged})
	got = listAudit(t, log, alice, 3)
	if len(got) != 3 || got[0].Action != app.AuditPasswordChanged || got[1].Detail != fmt.Sprint(app.AuditKeep+extra-1) {
		t.Errorf("after two more: %+v", got)
	}
	if got := listAudit(t, log, bob, 0); len(got) != 1 {
		t.Errorf("pruning alice's entries touched bob's: %+v", got)
	}
}

func auditFollowsUser(t *testing.T, newStore AuditStore) {
	log, env, deleteUser := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	record(t, log, app.AuditEntry{UserID: alice, At: t0, Action: app.AuditSignedUp})
	record(t, log, app.AuditEntry{UserID: bob, At: t0, Action: app.AuditSignedUp})
	deleteUser(t, alice)
	if got := listAudit(t, log, alice, 0); len(got) != 0 {
		t.Errorf("a deleted user's entries remain: %+v", got)
	}
	// A late entry for the deleted user, or one for an id that never existed,
	// is dropped without an error.
	for _, id := range []string{alice, unknownID, malformedID, ""} {
		record(t, log, app.AuditEntry{UserID: id, At: t0.Add(time.Minute), Action: app.AuditLoggedIn})
		if got := listAudit(t, log, id, 0); len(got) != 0 {
			t.Errorf("an entry was kept for %q: %+v", id, got)
		}
	}
	if got := listAudit(t, log, bob, 0); len(got) != 1 {
		t.Errorf("bob's entries = %+v", got)
	}
}
