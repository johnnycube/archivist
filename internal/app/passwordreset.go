package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// A forgotten password is replaced through a link sent to the account's
// email address (ADR 0024). The limits:
const (
	// PasswordResetWindow is how long a link works.
	PasswordResetWindow = 30 * time.Minute
	// MaxPasswordResetMails is how many links are sent for one email address
	// in LoginAttemptWindow; further requests are answered like the others
	// and send nothing, so nobody can fill somebody's inbox through here.
	MaxPasswordResetMails = 3
	// MaxPasswordResetRequests is how many requests one client may make in
	// LoginAttemptWindow, whatever the addresses; beyond it the request is
	// refused with a *TooManyAttemptsError.
	MaxPasswordResetRequests = 10
	// passwordResetSendTimeout bounds the work behind one request.
	passwordResetSendTimeout = 30 * time.Second
)

var (
	// ErrPasswordResetUnavailable means the server sends no mail
	// (Deps.Mailer or Deps.PublicURL missing).
	ErrPasswordResetUnavailable = errors.New("password reset by email is not set up on this server")
	// ErrPasswordResetExpired means the link is unknown, used, older than
	// PasswordResetWindow, or the password it was issued for has been
	// replaced since.
	ErrPasswordResetExpired = errors.New("this link does not work any more")
)

// PasswordResetEnabled reports whether the server sends reset links: it needs
// a mailer, the address the links point at, and the store of one-time tokens
// (which is the passkeys port's ceremony store).
func (a AuthService) PasswordResetEnabled() bool {
	return a.Mail != nil && a.PublicURL != "" && a.Passkeys != nil
}

// RequestPasswordReset sends a reset link to email if an account with a
// password has that address. Its answer says nothing about that:
//
//   - nil for a known and for an unknown address alike, and after the same
//     work: everything that depends on the account — the lookup, the token,
//     the mail — runs in the background (AuthService.Background), after the
//     throttle that both go through.
//   - ErrInvalidEmail for what is no address, a *TooManyAttemptsError once
//     the client (clientKey, see LogInGuarded) made MaxPasswordResetRequests;
//     neither depends on an account.
//
// An account without a password (created by an identity provider) gets no
// link: its first password is set while logged in, see ChangePassword.
func (a AuthService) RequestPasswordReset(ctx context.Context, email, clientKey string) error {
	if !a.PasswordResetEnabled() {
		return ErrPasswordResetUnavailable
	}
	email = domain.NormalizeEmail(email)
	if !validEmail(email) {
		return ErrInvalidEmail
	}
	send, err := a.passwordResetAllowed(ctx, email, clientKey)
	if err != nil || !send {
		return err
	}
	task := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), passwordResetSendTimeout)
		defer cancel()
		if err := a.sendPasswordReset(ctx, email); err != nil {
			a.log().Warn("password reset: no link sent", "err", err)
		}
	}
	if a.Background != nil {
		a.Background(task)
	} else {
		go task()
	}
	return nil
}

// passwordResetAllowed counts the request against its client and its
// address. send is false when the address had its mails: the request is then
// answered like any other.
func (a AuthService) passwordResetAllowed(ctx context.Context, email, clientKey string) (send bool, err error) {
	if a.Attempts == nil {
		return true, nil
	}
	now := clockOrNow(a.Clock)
	client, address := attemptKey("reset-client", clientKey), attemptKey("reset-address", email)
	n, oldest, err := a.Attempts.Failures(ctx, client, now, LoginAttemptWindow)
	if err != nil {
		return false, err
	}
	if n >= MaxPasswordResetRequests {
		return false, &TooManyAttemptsError{RetryAfter: max(oldest.Add(LoginAttemptWindow).Sub(now), time.Second)}
	}
	if err := a.Attempts.RecordFailure(ctx, client, now); err != nil {
		return false, err
	}
	n, _, err = a.Attempts.Failures(ctx, address, now, LoginAttemptWindow)
	if err != nil || n >= MaxPasswordResetMails {
		return false, err
	}
	return true, a.Attempts.RecordFailure(ctx, address, now)
}

// sendPasswordReset is the part of a request that knows whether the account
// exists: it stores a one-time token and mails the link that carries it.
func (a AuthService) sendPasswordReset(ctx context.Context, email string) error {
	u, ok, err := a.Users.ByEmail(ctx, email)
	if err != nil {
		return err
	}
	if !ok || u.PasswordHash == "" {
		return nil
	}
	now := clockOrNow(a.Clock)
	token := rand.Text()
	c := Ceremony{Kind: CeremonyPasswordReset, UserID: u.ID, State: passwordFingerprint(u.PasswordHash), Expires: now.Add(PasswordResetWindow)}
	if err := a.Passkeys.PutCeremony(ctx, hashSessionToken(token), c, now); err != nil {
		if errors.Is(err, ErrNotFound) { // deleted a moment ago
			return nil
		}
		return err
	}
	// The token travels in the fragment: browsers send it neither to the
	// server nor in a Referer, so no access log holds a working link.
	link := a.PublicURL + "/reset-password#token=" + token
	return a.Mail.Send(ctx, Mail{
		To:      u.Email,
		Subject: "Reset your Archivist password",
		Text: fmt.Sprintf(`Someone asked to reset the password of your Archivist account at %s.

Open this link to choose a new password. It works once, for %d minutes:

%s

If it was not you, ignore this message: your password stays as it is.
`, a.PublicURL, int(PasswordResetWindow.Minutes()), link),
	})
}

// ResetPassword replaces the password of the account a reset link was sent
// to, and ends all its sessions. It logs nobody in: the new password does,
// with the second factor if the account has one — a mailbox alone is not
// both.
//
// The link works once. It stops working when the password it was issued for
// is replaced by anything else (a change, another link, the operator), which
// the token carries a fingerprint of the password hash for. ErrWeakPassword
// leaves the link usable; everything else that goes wrong is
// ErrPasswordResetExpired.
func (a AuthService) ResetPassword(ctx context.Context, token, next string) error {
	if !a.PasswordResetEnabled() {
		return ErrPasswordResetUnavailable
	}
	if err := CheckPassword("", next); err != nil { // before the link is used
		return err
	}
	if token == "" {
		return ErrPasswordResetExpired
	}
	now := clockOrNow(a.Clock)
	key := hashSessionToken(token)
	c, ok, err := a.Passkeys.TakeCeremony(ctx, key, now)
	if err != nil {
		return err
	}
	if !ok || c.Kind != CeremonyPasswordReset {
		return ErrPasswordResetExpired
	}
	u, ok, err := a.Users.ByID(ctx, c.UserID)
	if err != nil {
		return err
	}
	if !ok || u.PasswordHash == "" || subtle.ConstantTimeCompare(passwordFingerprint(u.PasswordHash), c.State) != 1 {
		return ErrPasswordResetExpired
	}
	if err := CheckPassword(u.Email, next); err != nil {
		// Not the link's fault: it is put back for another try.
		if perr := a.Passkeys.PutCeremony(ctx, key, c, now); perr != nil {
			a.log().Warn("password reset: a link was used up by a refused password", "err", perr)
		}
		return err
	}
	hash, err := a.Hasher.Hash(next)
	if err != nil {
		return err
	}
	replaced, err := a.Users.ReplacePasswordFrom(ctx, u.ID, u.PasswordHash, hash)
	if err != nil {
		return err
	}
	if !replaced {
		return ErrPasswordResetExpired
	}
	a.audit(ctx, u.ID, AuditPasswordResetByMail, "") // it is replaced, whatever follows
	return a.Sessions.RevokeUser(ctx, u.ID)          // see replacePassword
}

// passwordFingerprint is what a reset token remembers of the password it was
// issued for: enough to tell that it was replaced, nothing to verify a
// guess against faster than the hash itself.
func passwordFingerprint(passwordHash string) []byte {
	sum := sha256.Sum256([]byte("archivist password reset\x00" + passwordHash))
	return sum[:]
}
