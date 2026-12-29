package memory

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// Passkeys is an in-memory app.Passkeys. On its own it keeps passkeys for
// any user id; NewStore wires it to the users, so that nothing is kept for a
// user that does not exist and everything goes with a deleted one.
type Passkeys struct {
	mu         sync.Mutex
	keys       []app.Passkey
	ceremonies map[string]app.Ceremony
	exists     func(userID string) bool // nil = every user exists
}

// NewPasskeys returns an empty store.
func NewPasskeys() *Passkeys { return &Passkeys{ceremonies: map[string]app.Ceremony{}} }

var _ app.Passkeys = (*Passkeys)(nil)

func clonePasskey(p app.Passkey) app.Passkey {
	p.CredentialID, p.Record = bytes.Clone(p.CredentialID), bytes.Clone(p.Record)
	return p
}

// Add stores p unless its credential is known or the user is full.
func (s *Passkeys) Add(_ context.Context, p app.Passkey, limit int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exists != nil && !s.exists(p.UserID) { // under the lock: deleteUser takes it too
		return "", app.ErrNotFound
	}
	n, known := 0, false
	for _, k := range s.keys {
		known = known || bytes.Equal(k.CredentialID, p.CredentialID)
		if k.UserID == p.UserID {
			n++
		}
	}
	if n >= limit { // the limit first, as the PostgreSQL store does
		return "", app.ErrTooManyPasskeys
	}
	if known {
		return "", app.ErrPasskeyExists
	}
	p = clonePasskey(p)
	p.ID, p.LastUsedAt = newID(), time.Time{}
	s.keys = append(s.keys, p)
	return p.ID, nil
}

// List returns the user's passkeys, oldest first.
func (s *Passkeys) List(_ context.Context, userID string) ([]app.Passkey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []app.Passkey
	for _, k := range s.keys {
		if k.UserID == userID {
			out = append(out, clonePasskey(k))
		}
	}
	slices.SortStableFunc(out, func(a, b app.Passkey) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// ByCredential finds a passkey by the authenticator's id of it.
func (s *Passkeys) ByCredential(_ context.Context, credentialID []byte) (app.Passkey, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.keys {
		if bytes.Equal(k.CredentialID, credentialID) {
			return clonePasskey(k), true, nil
		}
	}
	return app.Passkey{}, false, nil
}

// Used stores the record after a login.
func (s *Passkeys) Used(_ context.Context, userID, id string, record []byte, at time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.keys {
		if k.UserID == userID && k.ID == id {
			s.keys[i].Record, s.keys[i].LastUsedAt = bytes.Clone(record), at
			return true, nil
		}
	}
	return false, nil
}

// Remove deletes one passkey of the user.
func (s *Passkeys) Remove(_ context.Context, userID, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.keys)
	s.keys = slices.DeleteFunc(s.keys, func(k app.Passkey) bool { return k.UserID == userID && k.ID == id })
	return len(s.keys) < before, nil
}

// RemoveAll deletes the user's passkeys.
func (s *Passkeys) RemoveAll(_ context.Context, userID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.keys)
	s.keys = slices.DeleteFunc(s.keys, func(k app.Passkey) bool { return k.UserID == userID })
	return before - len(s.keys), nil
}

// PutCeremony stores c and forgets the expired ones.
func (s *Passkeys) PutCeremony(_ context.Context, key string, c app.Ceremony, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, old := range s.ceremonies {
		if old.Expires.Before(now) {
			delete(s.ceremonies, k)
		}
	}
	if c.UserID != "" && s.exists != nil && !s.exists(c.UserID) {
		return app.ErrNotFound
	}
	c.State = bytes.Clone(c.State)
	s.ceremonies[key] = c
	return nil
}

// TakeCeremony returns the ceremony under key, once.
func (s *Passkeys) TakeCeremony(_ context.Context, key string, now time.Time) (app.Ceremony, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.ceremonies[key]
	delete(s.ceremonies, key)
	if !ok || c.Expires.Before(now) {
		return app.Ceremony{}, false, nil
	}
	return c, true, nil
}

func (s *Passkeys) deleteUser(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = slices.DeleteFunc(s.keys, func(k app.Passkey) bool { return k.UserID == userID })
	for k, c := range s.ceremonies {
		if c.UserID == userID {
			delete(s.ceremonies, k)
		}
	}
}
