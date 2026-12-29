package app

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
)

// Passkeys (ADR 0022): a login with a WebAuthn credential instead of the
// password. The authenticator verifies its holder itself (fingerprint, face,
// PIN — user verification is required), so a passkey login is two factors in
// one step and asks for no TOTP code; the password login stays as it is.
//
// A passkey is added from a session and confirmed like every sensitive
// change (Confirmation); it is removed the same way. An account keeps its
// password or provider login: a passkey is an additional way in, never the
// only one, so losing the device locks nobody out.

const (
	// MaxPasskeys is how many passkeys one account holds.
	MaxPasskeys = 20
	// PasskeyCeremonyWindow is how long a challenge can be answered.
	PasskeyCeremonyWindow = 5 * time.Minute
	// maxPasskeyNameBytes bounds the name its owner gives a passkey.
	maxPasskeyNameBytes = 100
	// maxPasskeyResponseBytes bounds a WebAuthn response (an attestation with
	// a certificate chain is a few KiB).
	maxPasskeyResponseBytes = 64 << 10
)

// ErrPasskeysUnavailable is every passkey use case on a server that has no
// verifier: passkeys are bound to the address the server is reached at, and
// the operator did not say which that is (PUBLIC_URL).
var ErrPasskeysUnavailable = errors.New("passkeys are not available on this server")

// ErrCeremonyExpired is a WebAuthn response without its challenge: it took
// longer than PasskeyCeremonyWindow, was answered before, or was started for
// something else. The client starts over.
var ErrCeremonyExpired = errors.New("the passkey request expired; start again")

// ErrBadPasskeyName is a name that is not text of a sensible length.
var ErrBadPasskeyName = errors.New("a passkey name is at most 100 bytes of text")

// PasskeysEnabled reports whether this server offers passkeys.
func (a AuthService) PasskeysEnabled() bool { return a.Passkeys != nil && a.Verifier != nil }

func (a AuthService) passkeysReady() error {
	if !a.PasskeysEnabled() {
		return ErrPasskeysUnavailable
	}
	return nil
}

// ListPasskeys returns the user's passkeys, oldest first (none on a server
// without them).
func (a AuthService) ListPasskeys(ctx context.Context, userID string) ([]Passkey, error) {
	if !a.PasskeysEnabled() {
		return nil, nil
	}
	return a.Passkeys.List(ctx, userID)
}

// PasskeyRegisterStart begins adding a passkey to the account: it returns
// the options for navigator.credentials.create and the token of the ceremony,
// which the caller hands to the browser that asked and takes back with the
// answer. The change is confirmed here, before a challenge exists.
func (a AuthService) PasskeyRegisterStart(ctx context.Context, userID string, confirm Confirmation) (options []byte, token string, err error) {
	if err := a.passkeysReady(); err != nil {
		return nil, "", err
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", ErrNotFound
	}
	if err := a.reauthenticate(ctx, u, confirm); err != nil {
		return nil, "", err
	}
	existing, err := a.Passkeys.List(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if len(existing) >= MaxPasskeys {
		return nil, "", ErrTooManyPasskeys
	}
	options, state, err := a.Verifier.BeginRegistration(PasskeyUser{ID: u.ID, Name: u.Email}, existing)
	if err != nil {
		return nil, "", err
	}
	token, err = a.putCeremony(ctx, Ceremony{Kind: CeremonyPasskeyRegister, UserID: u.ID, State: state})
	return options, token, err
}

// PasskeyRegisterFinish verifies the browser's answer to PasskeyRegisterStart
// and stores the passkey under name ("" = "Passkey").
func (a AuthService) PasskeyRegisterFinish(ctx context.Context, userID, token, name string, response []byte) (Passkey, error) {
	if err := a.passkeysReady(); err != nil {
		return Passkey{}, err
	}
	name, err := passkeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	if len(response) > maxPasskeyResponseBytes {
		return Passkey{}, ErrPasskeyRejected
	}
	c, err := a.takeCeremony(ctx, token, CeremonyPasskeyRegister)
	if err != nil {
		return Passkey{}, err
	}
	if c.UserID != userID { // started in another account's session
		return Passkey{}, ErrCeremonyExpired
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return Passkey{}, err
	}
	if !ok {
		return Passkey{}, ErrNotFound
	}
	existing, err := a.Passkeys.List(ctx, userID)
	if err != nil {
		return Passkey{}, err
	}
	credentialID, record, err := a.Verifier.FinishRegistration(PasskeyUser{ID: u.ID, Name: u.Email}, existing, c.State, response)
	if err != nil {
		return Passkey{}, err
	}
	p := Passkey{UserID: userID, CredentialID: credentialID, Record: record, Name: name, CreatedAt: clockOrNow(a.Clock)}
	if p.ID, err = a.Passkeys.Add(ctx, p, MaxPasskeys); err != nil {
		return Passkey{}, err
	}
	a.audit(ctx, userID, AuditPasskeyAdded, name)
	return p, nil
}

// RemovePasskey deletes one of the user's passkeys, confirmed like every
// sensitive change. ErrNotFound for an id that is not a passkey of theirs.
func (a AuthService) RemovePasskey(ctx context.Context, userID, id string, confirm Confirmation) error {
	if err := a.passkeysReady(); err != nil {
		return err
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	if err := a.reauthenticate(ctx, u, confirm); err != nil {
		return err
	}
	name := ""
	list, err := a.Passkeys.List(ctx, userID)
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.ID == id {
			name = p.Name
		}
	}
	removed, err := a.Passkeys.Remove(ctx, userID, id)
	if err != nil {
		return err
	}
	if !removed {
		return ErrNotFound
	}
	a.audit(ctx, userID, AuditPasskeyRemoved, name)
	return nil
}

// PasskeyLoginStart begins a login with a passkey: the options for
// navigator.credentials.get and the ceremony's token. It names no account —
// the authenticator offers the passkeys it holds for this server — so there
// is nothing here that tells whether an account exists.
func (a AuthService) PasskeyLoginStart(ctx context.Context) (options []byte, token string, err error) {
	if err := a.passkeysReady(); err != nil {
		return nil, "", err
	}
	options, state, err := a.Verifier.BeginLogin()
	if err != nil {
		return nil, "", err
	}
	token, err = a.putCeremony(ctx, Ceremony{Kind: CeremonyPasskeyLogin, State: state})
	return options, token, err
}

// PasskeyLoginFinish verifies the browser's answer to PasskeyLoginStart and
// logs its user in; previousToken is as in logIn. Whatever does not verify —
// an unknown passkey, a wrong signature, a removed account — is
// ErrInvalidCredentials, and ErrCeremonyExpired when the challenge is gone.
//
// An authenticator whose counter went backwards is refused: two copies of
// the credential are in use, and one of them is not its owner's. The owner
// still has the password or provider login, and removes the passkey there.
func (a AuthService) PasskeyLoginFinish(ctx context.Context, token string, response []byte, previousToken string) (domain.User, string, error) {
	if err := a.passkeysReady(); err != nil {
		return domain.User{}, "", err
	}
	if len(response) > maxPasskeyResponseBytes {
		return domain.User{}, "", ErrInvalidCredentials
	}
	c, err := a.takeCeremony(ctx, token, CeremonyPasskeyLogin)
	if err != nil {
		return domain.User{}, "", err
	}
	got, err := a.Verifier.FinishLogin(c.State, response, func(credentialID []byte) (Passkey, error) {
		p, ok, err := a.Passkeys.ByCredential(ctx, credentialID)
		if err == nil && !ok {
			err = ErrNotFound
		}
		return p, err
	})
	switch {
	case errors.Is(err, ErrPasskeyRejected), errors.Is(err, ErrNotFound):
		// The client learns nothing; the operator with a wrong PUBLIC_URL or
		// a proxy that rewrites the origin finds the reason here.
		a.log().Info("passkey login rejected", "err", err)
		return domain.User{}, "", ErrInvalidCredentials
	case err != nil:
		return domain.User{}, "", err
	}
	p := got.Passkey
	if got.Cloned {
		a.log().Warn("passkey login refused: the authenticator's counter went backwards", "user", p.UserID, "passkey", p.ID)
		// The one failed login the owner is told about: it says a copy exists.
		a.audit(ctx, p.UserID, AuditPasskeyCloned, p.Name)
		return domain.User{}, "", ErrInvalidCredentials
	}
	u, ok, err := a.Users.ByID(ctx, p.UserID)
	if err != nil {
		return domain.User{}, "", err
	}
	if !ok {
		return domain.User{}, "", ErrInvalidCredentials
	}
	session, err := a.passkeySession(ctx, u.ID, p, got.Record, previousToken)
	if err != nil {
		return domain.User{}, "", err
	}
	a.audit(ctx, u.ID, AuditLoggedInPasskey, p.Name)
	return u, session, nil
}

// passkeySession records the use of p and starts the session of a verified
// passkey login. ErrInvalidCredentials when the passkey is gone, before or
// after.
func (a AuthService) passkeySession(ctx context.Context, userID string, p Passkey, record []byte, previousToken string) (string, error) {
	now := clockOrNow(a.Clock)
	// Before the session: a passkey removed a moment ago logs nobody in.
	if still, err := a.Passkeys.Used(ctx, userID, p.ID, record, now); err != nil {
		return "", err
	} else if !still {
		return "", ErrInvalidCredentials
	}
	session, err := a.startSession(ctx, userID, previousToken, now)
	if err != nil {
		return "", err
	}
	// And after it: whoever removed the passkey meanwhile ended the sessions
	// there were (AdminService.RemovePasskeys) — this one came after.
	if kept, ok, err := a.Passkeys.ByCredential(ctx, p.CredentialID); err != nil || !ok || kept.ID != p.ID || kept.UserID != userID {
		if err == nil {
			err = ErrInvalidCredentials
		}
		return "", errors.Join(err, a.Sessions.Revoke(ctx, hashSessionToken(session)))
	}
	return session, nil
}

// putCeremony stores c for PasskeyCeremonyWindow and returns its token, which
// exists in the clear only in this return value.
func (a AuthService) putCeremony(ctx context.Context, c Ceremony) (string, error) {
	now := clockOrNow(a.Clock)
	c.Expires = now.Add(PasskeyCeremonyWindow)
	token := rand.Text()
	if err := a.Passkeys.PutCeremony(ctx, hashSessionToken(token), c, now); err != nil {
		return "", err
	}
	return token, nil
}

// takeCeremony consumes the ceremony of token; one of another kind is as
// gone as one that expired (and is consumed all the same).
func (a AuthService) takeCeremony(ctx context.Context, token, kind string) (Ceremony, error) {
	if token == "" {
		return Ceremony{}, ErrCeremonyExpired
	}
	c, ok, err := a.Passkeys.TakeCeremony(ctx, hashSessionToken(token), clockOrNow(a.Clock))
	if err != nil {
		return Ceremony{}, err
	}
	if !ok || c.Kind != kind {
		return Ceremony{}, ErrCeremonyExpired
	}
	return c, nil
}

// passkeyName is the name a passkey is stored under: trimmed text, "Passkey"
// when its owner gave none.
func passkeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Passkey", nil
	}
	if len(name) > maxPasskeyNameBytes || !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", ErrBadPasskeyName
	}
	return name, nil
}
