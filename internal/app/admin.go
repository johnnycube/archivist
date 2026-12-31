package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/johnnycube/archivist/internal/domain"
)

// AdminService is the operator's use case — what `archivist admin` drives.
// There is no session and no transport: whoever can run the server binary
// against its database is the operator. It is how the first account comes
// into being when signup is closed (ALLOW_SIGNUP=0, the default), and how a
// forgotten password is reset on a server that sends no email.
type AdminService struct {
	Auth   AuthService
	Import ImportService
}

// UserSummary is one line of the operator's user list.
type UserSummary struct {
	User domain.User
	// LinkedProviders are the identity providers the user has logged in
	// through (configured or not).
	LinkedProviders []string
	Usage           JobUsage
}

// ErrNoSuchUser is returned when no account has the email.
var ErrNoSuchUser = fmt.Errorf("%w: no account with that email", ErrNotFound)

// CreateUser creates an account with a password, whatever ALLOW_SIGNUP says.
// The password policy (CheckPassword) applies.
func (s AdminService) CreateUser(ctx context.Context, email, password string) (domain.User, error) {
	email = domain.NormalizeEmail(email)
	if !validEmail(email) {
		return domain.User{}, ErrInvalidEmail
	}
	if err := CheckPassword(email, password); err != nil {
		return domain.User{}, err
	}
	hash, err := s.Auth.Hasher.Hash(password)
	if err != nil {
		return domain.User{}, err
	}
	u, err := s.Auth.Users.Create(ctx, email, hash)
	if err == nil {
		s.Auth.audit(ctx, u.ID, AuditSignedUp, "")
	}
	return u, err
}

// ResetPassword sets the account's password and ends all its sessions.
func (s AdminService) ResetPassword(ctx context.Context, email, password string) error {
	u, err := s.user(ctx, email)
	if err != nil {
		return err
	}
	if err := CheckPassword(u.Email, password); err != nil {
		return err
	}
	hash, err := s.Auth.Hasher.Hash(password)
	if err != nil {
		return err
	}
	return s.Auth.replacePassword(ctx, u.ID, hash, AuditPasswordReset)
}

// DisableTwoFactor switches the account's second factor off, for the owner
// who lost the authenticator and the recovery codes. It reports whether one
// was on. The password and the sessions stay as they are.
func (s AdminService) DisableTwoFactor(ctx context.Context, email string) (bool, error) {
	if !s.Auth.secondFactorsOn() {
		return false, ErrSecondFactorUnavailable
	}
	u, err := s.user(ctx, email)
	if err != nil {
		return false, err
	}
	was, err := s.Auth.SecondFactors.Remove(ctx, u.ID)
	if err != nil {
		return false, err
	}
	if was {
		s.Auth.audit(ctx, u.ID, AuditTwoFactorReset, "")
	}
	return was, nil
}

// RemovePasskeys deletes every passkey of the account and ends all its
// sessions: what the operator does when somebody else may have added one. It
// returns how many were removed. It needs the store only, not a verifier, so
// it works on a server that has passkeys switched off.
func (s AdminService) RemovePasskeys(ctx context.Context, email string) (int, error) {
	if s.Auth.Passkeys == nil {
		return 0, ErrPasskeysUnavailable
	}
	u, err := s.user(ctx, email)
	if err != nil {
		return 0, err
	}
	n, err := s.Auth.Passkeys.RemoveAll(ctx, u.ID)
	if err != nil {
		return 0, err
	}
	// After the passkeys: a login with one that got in between is ended too.
	if err := s.Auth.Sessions.RevokeUser(ctx, u.ID); err != nil {
		return n, err
	}
	if n > 0 {
		s.Auth.audit(ctx, u.ID, AuditPasskeysRemovedByAdm, "")
	}
	return n, nil
}

// UnlinkLogins removes every external login of the account and ends all its
// sessions: what the operator does when somebody else may have linked one.
// It returns how many were removed. An account without a password would be
// left with no way in, so it is refused with ErrLastLogin (reset the
// password first).
func (s AdminService) UnlinkLogins(ctx context.Context, email string) (int, error) {
	u, err := s.user(ctx, email)
	if err != nil {
		return 0, err
	}
	if u.PasswordHash == "" {
		return 0, ErrLastLogin
	}
	// Sessions go first as well as last: a link attempt in flight re-checks
	// its session after writing (linkAsserted), so one that writes after the
	// listing below finds its session gone and takes its link back.
	if err := s.Auth.Sessions.RevokeUser(ctx, u.ID); err != nil {
		return 0, err
	}
	ids, err := s.Auth.Users.Identities(ctx, u.ID)
	if err != nil {
		return 0, err
	}
	n := 0
	var unlinkErr error
	for _, id := range ids {
		removed, err := s.Auth.Users.UnlinkIdentity(ctx, u.ID, id.Provider, id.Subject, nil)
		if err != nil {
			unlinkErr = err
			break
		}
		if removed {
			n++
		}
	}
	if n > 0 {
		s.Auth.audit(ctx, u.ID, AuditLoginsUnlinkedByAdm, "")
	}
	// Also when the loop stopped early: whoever used a login that IS gone
	// must not keep a session.
	return n, errors.Join(unlinkErr, s.Auth.Sessions.RevokeUser(ctx, u.ID))
}

// Users lists every account with what it holds.
func (s AdminService) Users(ctx context.Context) ([]UserSummary, error) {
	users, err := s.Auth.Users.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserSummary, 0, len(users))
	for _, u := range users {
		linked, err := s.Auth.Users.LinkedProviders(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		usage, err := s.Import.Jobs.Usage(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, UserSummary{User: u, LinkedProviders: linked, Usage: usage})
	}
	return out, nil
}

// DeleteUser deletes the account and all its data, as DeleteAccount does
// without the password; refused (ErrJobBusy) while one of its imports is
// queued or running — cancel those first — or if one ran during the deletion.
func (s AdminService) DeleteUser(ctx context.Context, email string) error {
	u, err := s.user(ctx, email)
	if err != nil {
		return err
	}
	return s.Auth.deleteUser(ctx, u.ID)
}

// Imports lists the account's most recent imports.
func (s AdminService) Imports(ctx context.Context, email string, limit int) ([]domain.ImportJob, error) {
	u, err := s.user(ctx, email)
	if err != nil {
		return nil, err
	}
	return s.Import.RecentJobs(ctx, u.ID, limit)
}

// CancelImport cancels one of the account's imports (ImportService.CancelJob).
func (s AdminService) CancelImport(ctx context.Context, email, jobID string) (domain.ImportJob, error) {
	u, err := s.user(ctx, email)
	if err != nil {
		return domain.ImportJob{}, err
	}
	return s.Import.CancelJob(ctx, u.ID, jobID)
}

func (s AdminService) user(ctx context.Context, email string) (domain.User, error) {
	u, ok, err := s.Auth.Users.ByEmail(ctx, email)
	if err == nil && !ok {
		err = ErrNoSuchUser
	}
	return u, err
}
