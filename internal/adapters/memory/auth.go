package memory

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"

	"github.com/google/uuid"
)

// newID mirrors Postgres' gen_random_uuid(): a random (v4) UUID.
func newID() string { return uuid.NewString() }

// Users is an in-memory app.Users.
type Users struct {
	mu         sync.RWMutex
	byEmail    map[string]domain.User
	byID       map[string]domain.User
	identities map[identityKey]identity
	// onDelete is what a user's deletion cascades to (set by NewStore; a
	// stand-alone Users has nothing to cascade to).
	onDelete []func(userID string)
	// deleteIdleJobs is the first step of DeleteIdle (set by NewStore).
	deleteIdleJobs func(userID string, lastClaim int64) bool
	// onPassword is what replacing a user's password ends (set by NewStore:
	// their sessions).
	onPassword []func(userID string)
}

type identityKey struct{ provider, subject string }

// identity is what an external identity is linked to, and since when.
type identity struct {
	userID, email string
	linkedAt      time.Time
}

func NewUsers() *Users {
	return &Users{byEmail: map[string]domain.User{}, byID: map[string]domain.User{}, identities: map[identityKey]identity{}}
}

var _ app.Users = (*Users)(nil)

func (m *Users) Create(_ context.Context, email, hash string) (domain.User, error) {
	email = domain.NormalizeEmail(email)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byEmail[email]; ok {
		return domain.User{}, app.ErrEmailTaken
	}
	u := domain.User{ID: newID(), Email: email, PasswordHash: hash}
	m.byEmail[email] = u
	m.byID[u.ID] = u
	return u, nil
}

func (m *Users) ByEmail(_ context.Context, email string) (domain.User, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byEmail[domain.NormalizeEmail(email)]
	return u, ok, nil
}

func (m *Users) ByID(_ context.Context, id string) (domain.User, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	return u, ok, nil
}

// UpgradeHash swaps the hash from → to (see app.Users).
func (m *Users) UpgradeHash(_ context.Context, id, from, to string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.byID[id]
	if !ok || u.PasswordHash != from {
		return false, nil
	}
	u.PasswordHash = to
	m.byID[id] = u
	m.byEmail[u.Email] = u
	return true, nil
}

// PasswordHash reads the current hash; ReplacePassword holds the same lock
// until the sessions are gone.
func (m *Users) PasswordHash(_ context.Context, id string) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	return u.PasswordHash, ok, nil
}

// ReplacePassword stores the hash and, in a Store, ends the user's sessions
// before anybody else sees the new hash (see app.Users).
func (m *Users) ReplacePassword(_ context.Context, id, hash string) error {
	m.replacePassword(id, nil, hash)
	return nil
}

// ReplacePasswordFrom is ReplacePassword if the hash still is from.
func (m *Users) ReplacePasswordFrom(_ context.Context, id, from, to string) (bool, error) {
	return m.replacePassword(id, &from, to), nil
}

func (m *Users) replacePassword(id string, from *string, to string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.byID[id]
	if !ok || from != nil && u.PasswordHash != *from {
		return false
	}
	u.PasswordHash = to
	m.byID[id] = u
	m.byEmail[u.Email] = u
	for _, f := range m.onPassword {
		f(id)
	}
	return true
}

// Delete removes the user and, in a Store, everything they own — the
// equivalent of PostgreSQL's ON DELETE CASCADE.
func (m *Users) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	u, ok := m.byID[id]
	if ok {
		delete(m.byEmail, u.Email)
		delete(m.byID, id)
		for k, i := range m.identities {
			if i.userID == id {
				delete(m.identities, k)
			}
		}
	}
	cascade := m.onDelete
	m.mu.Unlock()
	if ok {
		for _, f := range cascade {
			f(id)
		}
	}
	return nil
}

// DeleteIdle deletes the user's jobs, if they are idle and as they were, and
// then the user: a user without jobs gets none any more (Jobs.create).
func (m *Users) DeleteIdle(ctx context.Context, id string, lastClaim int64) error {
	if _, ok, err := m.ByID(ctx, id); err != nil || !ok {
		return err
	}
	if m.deleteIdleJobs != nil && !m.deleteIdleJobs(id, lastClaim) {
		if _, ok, err := m.ByID(ctx, id); err != nil || !ok { // deleted meanwhile
			return err
		}
		return app.ErrJobBusy
	}
	return m.Delete(ctx, id)
}

// ByIdentity finds the user an external identity is linked to.
func (m *Users) ByIdentity(_ context.Context, provider, subject string) (domain.User, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.identities[identityKey{provider, subject}]
	if !ok {
		return domain.User{}, false, nil
	}
	u, ok := m.byID[i.userID]
	return u, ok, nil
}

// LinkIdentity attaches an external identity to a user (see app.Users).
func (m *Users) LinkIdentity(_ context.Context, userID, provider, subject, email string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[userID]; !ok {
		return fmt.Errorf("link identity to user %q: %w", userID, app.ErrNotFound)
	}
	key := identityKey{provider, subject}
	i, ok := m.identities[key]
	if ok && i.userID != userID {
		return app.ErrIdentityTaken
	}
	if !ok {
		i = identity{userID: userID, linkedAt: time.Now()}
	}
	i.email = email
	m.identities[key] = i
	return nil
}

// Identities lists the user's external identities.
func (m *Users) Identities(_ context.Context, userID string) ([]domain.Identity, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []domain.Identity{}
	for k, i := range m.identities {
		if i.userID == userID {
			out = append(out, domain.Identity{Provider: k.provider, Subject: k.subject, Email: i.email, LinkedAt: i.linkedAt})
		}
	}
	slices.SortFunc(out, func(a, b domain.Identity) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), a.LinkedAt.Compare(b.LinkedAt), strings.Compare(a.Subject, b.Subject))
	})
	return out, nil
}

// UnlinkIdentity removes an identity of the user's (see app.Users).
func (m *Users) UnlinkIdentity(_ context.Context, userID, provider, subject string, usable []string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.byID[userID]
	key := identityKey{provider, subject}
	if i, linked := m.identities[key]; !ok || !linked || i.userID != userID {
		return false, nil
	}
	if u.PasswordHash == "" {
		others := 0
		for k, i := range m.identities {
			if i.userID == userID && k != key && slices.Contains(usable, k.provider) {
				others++
			}
		}
		if others == 0 {
			return false, app.ErrLastLogin
		}
	}
	delete(m.identities, key)
	return true, nil
}

// LinkedProviders lists the providers the user has an identity at.
func (m *Users) LinkedProviders(_ context.Context, userID string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := map[string]bool{}
	out := []string{}
	for k, i := range m.identities {
		if i.userID == userID && !seen[k.provider] {
			seen[k.provider] = true
			out = append(out, k.provider)
		}
	}
	slices.Sort(out)
	return out, nil
}

// List returns every user, ordered by email.
func (m *Users) List(context.Context) ([]domain.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.User, 0, len(m.byEmail))
	for _, u := range m.byEmail {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b domain.User) int { return strings.Compare(a.Email, b.Email) })
	return out, nil
}

// MarkEmailVerified records that a provider vouched for the user's email.
func (m *Users) MarkEmailVerified(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.byID[id]
	if !ok {
		return nil
	}
	u.EmailVerified = true
	m.byID[id] = u
	m.byEmail[u.Email] = u
	return nil
}

// Accounts is an in-memory app.Accounts.
type Accounts struct {
	mu sync.Mutex
	m  map[accountKey]account
	// events counts the events of an account (set by NewStore; nil = 0).
	events func(userID, accountID string) int
	// relabel moves the user's import jobs of a source from one label to
	// another, or refuses with app.ErrJobBusy (set by NewStore; nil = there
	// are no jobs).
	relabel func(userID, source, from, to string) error
}

type account struct {
	id      string
	created time.Time
}

type accountKey struct{ userID, source, label string }

// NewAccounts returns an empty account store.
func NewAccounts() *Accounts { return &Accounts{m: map[accountKey]account{}} }

var _ app.Accounts = (*Accounts)(nil)

func (a *Accounts) Ensure(_ context.Context, userID, source, label string) (string, error) {
	if label == "" {
		label = "default"
	}
	key := accountKey{userID, source, label}
	a.mu.Lock()
	defer a.mu.Unlock()
	if acc, ok := a.m[key]; ok {
		return acc.id, nil
	}
	id := newID()
	a.m[key] = account{id: id, created: time.Now().UTC()}
	return id, nil
}

// Rename rekeys the account. The jobs go first: they are what can refuse, and
// both happen under the accounts' lock, which an Ensure of the worker needs.
func (a *Accounts) Rename(_ context.Context, userID, accountID, label string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, acc := range a.m {
		if k.userID != userID || acc.id != accountID {
			continue
		}
		if k.label == label {
			return true, nil
		}
		to := accountKey{userID, k.source, label}
		if _, taken := a.m[to]; taken {
			return false, app.ErrLabelTaken
		}
		if a.relabel != nil {
			if err := a.relabel(userID, k.source, k.label, label); err != nil {
				return false, err
			}
		}
		delete(a.m, k)
		a.m[to] = acc
		return true, nil
	}
	return false, nil
}

// List returns the user's connections by source, then label.
func (a *Accounts) List(_ context.Context, userID string) ([]app.SourceAccount, error) {
	a.mu.Lock()
	var out []app.SourceAccount
	for k, acc := range a.m {
		if k.userID == userID {
			out = append(out, app.SourceAccount{ID: acc.id, Source: k.source, Label: k.label, CreatedAt: acc.created})
		}
	}
	a.mu.Unlock() // not held while counting: the events have their own lock
	slices.SortFunc(out, func(x, y app.SourceAccount) int {
		return cmp.Or(cmp.Compare(x.Source, y.Source), cmp.Compare(x.Label, y.Label))
	})
	if a.events != nil {
		for i := range out {
			out[i].Events = a.events(userID, out[i].ID)
		}
	}
	return out, nil
}

func (a *Accounts) deleteUser(userID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k := range a.m {
		if k.userID == userID {
			delete(a.m, k)
		}
	}
}
