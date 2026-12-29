package crypto

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// SealedSecondFactors is an app.SecondFactors that keeps the TOTP secret
// sealed in the store behind it (ADR 0023): the use cases see the secret,
// the database holds "sealed:v1:…". The seal is bound to the purpose and the
// user id.
//
// A secret that is stored unsealed (from before there was a key), or sealed
// with a previous key, is read as it is and sealed with the current key on
// the way: every account is converted the next time its secret is needed.
// Without a key nothing is sealed and nothing changes; a sealed secret then
// does not open (ErrSealKey) — the second factor fails closed.
type SealedSecondFactors struct {
	Inner  app.SecondFactors
	Sealer *Sealer
	// Log receives a re-seal that could not be stored (nil = discard).
	Log *slog.Logger
}

var _ app.SecondFactors = SealedSecondFactors{}

// bound is what a TOTP secret's seal is bound to: its purpose and its user,
// so that it opens neither in another user's row nor as another kind of
// secret of the same user.
func bound(userID string) string { return "totp:" + userID }

// Begin seals the pending secret.
func (s SealedSecondFactors) Begin(ctx context.Context, userID, secret string, now time.Time) (bool, error) {
	sealed, err := s.Sealer.Seal(secret, bound(userID))
	if err != nil {
		return false, err
	}
	return s.Inner.Begin(ctx, userID, sealed, now)
}

// stored returns the secret as the store holds it, when it is secret.
func (s SealedSecondFactors) stored(ctx context.Context, userID, secret string) (string, bool, error) {
	st, ok, err := s.Inner.Get(ctx, userID)
	if err != nil || !ok {
		return "", false, err
	}
	plain, _, err := s.Sealer.Open(st.Secret, bound(userID))
	if err != nil {
		return "", false, err
	}
	return st.Secret, subtle.ConstantTimeCompare([]byte(plain), []byte(secret)) == 1, nil
}

// Confirm confirms the pending secret while it is secret. The store compares
// what it holds, so of two confirmations one wins there as before.
func (s SealedSecondFactors) Confirm(ctx context.Context, userID, secret string, step int64, recoveryHashes []string, now time.Time) (bool, error) {
	// Twice at most: a read in between may have sealed the pending secret
	// with the current key, which changes what the store holds and not what
	// it is.
	for range 2 {
		held, same, err := s.stored(ctx, userID, secret)
		if err != nil || !same {
			return false, err
		}
		if ok, err := s.Inner.Confirm(ctx, userID, held, step, recoveryHashes, now); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// Get returns the state with the secret opened, and seals it with the
// current key when it was not.
func (s SealedSecondFactors) Get(ctx context.Context, userID string) (app.TOTPState, bool, error) {
	st, ok, err := s.Inner.Get(ctx, userID)
	if err != nil || !ok {
		return app.TOTPState{}, false, err
	}
	plain, current, err := s.Sealer.Open(st.Secret, bound(userID))
	if err != nil {
		return app.TOTPState{}, false, err
	}
	if !current {
		s.reseal(ctx, userID, st.Secret, plain)
	}
	st.Secret = plain
	return st, true, nil
}

// reseal stores plain sealed with the current key in the place of held. It
// is an improvement, not a condition: a failure is logged and the next read
// tries again.
func (s SealedSecondFactors) reseal(ctx context.Context, userID, held, plain string) {
	sealed, err := s.Sealer.Seal(plain, bound(userID))
	if err == nil {
		_, err = s.Inner.Reseal(ctx, userID, held, sealed)
	}
	if err != nil && s.Log != nil {
		s.Log.Warn("two-factor secret not sealed with the current key", "user", userID, "err", err)
	}
}

// Reseal replaces the secret from by to, both as the use cases see them.
func (s SealedSecondFactors) Reseal(ctx context.Context, userID, from, to string) (bool, error) {
	held, same, err := s.stored(ctx, userID, from)
	if err != nil || !same {
		return false, err
	}
	sealed, err := s.Sealer.Seal(to, bound(userID))
	if err != nil {
		return false, err
	}
	return s.Inner.Reseal(ctx, userID, held, sealed)
}

// UseStep passes through: it does not touch the secret.
func (s SealedSecondFactors) UseStep(ctx context.Context, userID string, step int64) (bool, error) {
	return s.Inner.UseStep(ctx, userID, step)
}

// UseRecoveryCode passes through.
func (s SealedSecondFactors) UseRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (bool, error) {
	return s.Inner.UseRecoveryCode(ctx, userID, codeHash, now)
}

// ReplaceRecoveryCodes passes through.
func (s SealedSecondFactors) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) (bool, error) {
	return s.Inner.ReplaceRecoveryCodes(ctx, userID, hashes)
}

// Remove passes through: a secret that no key opens can still be removed.
func (s SealedSecondFactors) Remove(ctx context.Context, userID string) (bool, error) {
	return s.Inner.Remove(ctx, userID)
}

// Abandon passes through.
func (s SealedSecondFactors) Abandon(ctx context.Context, userID string) error {
	return s.Inner.Abandon(ctx, userID)
}
