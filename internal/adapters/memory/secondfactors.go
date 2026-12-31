package memory

import (
	"context"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// SecondFactors is an in-memory app.SecondFactors. On its own it keeps a
// secret for any user id; NewStore wires it to the users, so that nothing is
// kept for a user that does not exist and everything goes with a deleted one.
type SecondFactors struct {
	mu     sync.Mutex
	byUser map[string]*secondFactor
	exists func(userID string) bool // nil = every user exists
}

type secondFactor struct {
	secret      string
	since       time.Time
	confirmedAt time.Time // zero = pending
	lastStep    int64
	codes       map[string]bool // recovery code hash → used
}

// NewSecondFactors returns an empty store.
func NewSecondFactors() *SecondFactors {
	return &SecondFactors{byUser: map[string]*secondFactor{}}
}

var _ app.SecondFactors = (*SecondFactors)(nil)

// Begin stores a pending secret unless a confirmed one is there.
func (s *SecondFactors) Begin(_ context.Context, userID, secret string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exists != nil && !s.exists(userID) { // under the lock: deleteUser takes it too
		return false, nil
	}
	if f := s.byUser[userID]; f != nil && !f.confirmedAt.IsZero() {
		return false, nil
	}
	s.byUser[userID] = &secondFactor{secret: secret, since: now}
	return true, nil
}

// Confirm turns the pending secret into the confirmed one.
func (s *SecondFactors) Confirm(_ context.Context, userID, secret string, step int64, recoveryHashes []string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil || !f.confirmedAt.IsZero() || f.secret != secret {
		return false, nil
	}
	f.confirmedAt, f.lastStep, f.codes = now, step, codeSet(recoveryHashes)
	return true, nil
}

func codeSet(hashes []string) map[string]bool {
	set := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		set[h] = false
	}
	return set
}

// Get returns the user's state.
func (s *SecondFactors) Get(_ context.Context, userID string) (app.TOTPState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil {
		return app.TOTPState{}, false, nil
	}
	st := app.TOTPState{Secret: f.secret, Since: f.since, Confirmed: !f.confirmedAt.IsZero(), ConfirmedAt: f.confirmedAt, LastStep: f.lastStep}
	for _, used := range f.codes {
		if !used {
			st.RecoveryCodes++
		}
	}
	return st, true, nil
}

// UseStep accepts a step newer than every one used before.
func (s *SecondFactors) UseStep(_ context.Context, userID string, step int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil || f.confirmedAt.IsZero() || step <= f.lastStep {
		return false, nil
	}
	f.lastStep = step
	return true, nil
}

// UseRecoveryCode consumes an unused recovery code.
func (s *SecondFactors) UseRecoveryCode(_ context.Context, userID, codeHash string, _ time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil || f.confirmedAt.IsZero() {
		return false, nil
	}
	if used, ok := f.codes[codeHash]; !ok || used {
		return false, nil
	}
	f.codes[codeHash] = true
	return true, nil
}

// ReplaceRecoveryCodes swaps the codes of a confirmed secret.
func (s *SecondFactors) ReplaceRecoveryCodes(_ context.Context, userID string, hashes []string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil || f.confirmedAt.IsZero() {
		return false, nil
	}
	f.codes = codeSet(hashes)
	return true, nil
}

// Remove deletes the user's secret and codes.
func (s *SecondFactors) Remove(_ context.Context, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	delete(s.byUser, userID)
	return f != nil && !f.confirmedAt.IsZero(), nil
}

// Abandon deletes a pending secret.
func (s *SecondFactors) Abandon(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.byUser[userID]; f != nil && f.confirmedAt.IsZero() {
		delete(s.byUser, userID)
	}
	return nil
}

func (s *SecondFactors) deleteUser(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byUser, userID)
}

// Reseal swaps the stored secret while it is from.
func (s *SecondFactors) Reseal(_ context.Context, userID, from, to string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.byUser[userID]
	if f == nil || f.secret != from {
		return false, nil
	}
	f.secret = to
	return true, nil
}
