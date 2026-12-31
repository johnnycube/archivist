package memory

import (
	"context"
	"slices"
	"sync"

	"github.com/johnnycube/archivist/internal/app"
)

// Audit is an in-memory app.AuditLog. On its own it records for any user id;
// NewStore wires it to the users, so that entries go with a deleted user and
// none is recorded for one that does not exist.
type Audit struct {
	mu      sync.Mutex
	entries map[string][]app.AuditEntry // user id → oldest first
	exists  func(userID string) bool    // nil = every user exists
}

// NewAudit returns an empty audit log.
func NewAudit() *Audit { return &Audit{entries: map[string][]app.AuditEntry{}} }

var _ app.AuditLog = (*Audit)(nil)

// Record inserts the entry in At order and removes the oldest others beyond
// app.AuditKeep.
func (a *Audit) Record(_ context.Context, e app.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exists != nil && !a.exists(e.UserID) { // under the lock: deleteUser takes it too
		return nil
	}
	list := a.entries[e.UserID]
	// After every entry that is not newer: equal instants keep insertion order.
	i := len(list)
	for i > 0 && list[i-1].At.After(e.At) {
		i--
	}
	list = slices.Insert(list, i, e)
	for len(list) > app.AuditKeep {
		oldest := 0
		if i == 0 { // the entry just recorded stays (see app.AuditLog)
			oldest = 1
		}
		list = slices.Delete(list, oldest, oldest+1)
		i--
	}
	a.entries[e.UserID] = list
	return nil
}

// List returns the user's newest entries, newest first.
func (a *Audit) List(_ context.Context, userID string, limit int) ([]app.AuditEntry, error) {
	if limit <= 0 || limit > app.AuditListMax {
		limit = app.AuditListMax
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	list := a.entries[userID]
	out := make([]app.AuditEntry, 0, min(limit, len(list)))
	for i := len(list) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, list[i])
	}
	return out, nil
}

func (a *Audit) deleteUser(userID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.entries, userID)
}
