package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// OIDC login (OpenID Connect, authorization-code flow with PKCE).
//
// The transport drives it in two steps. OIDCStart makes the authorization URL
// and the attempt's secrets (state, nonce, PKCE verifier), which the browser
// carries in a short-lived cookie; OIDCFinish redeems the code the provider
// sent back and maps the asserted identity to a user. The protocol itself is
// behind the OIDCProvider port (adapters/oidc): this package sees claims, not
// tokens.

// OIDCClaims is what a provider asserts about the person who just logged in.
type OIDCClaims struct {
	// Subject is the provider's stable id for the person; (provider, subject)
	// is the identity linked to a user.
	Subject string
	Email   string
	// EmailVerified is the provider's own word that Email belongs to the
	// person. Only a verified email may attach a login to an existing account.
	EmailVerified bool
	Name          string
	// AuthTime is when the person authenticated at the provider (the ID
	// token's auth_time), which may be long before this login: a provider
	// with a session of its own logs people in without asking again. Zero
	// when the provider does not say.
	AuthTime time.Time
}

// OIDCProvider is the driven port to one OpenID Connect provider.
type OIDCProvider interface {
	// AuthCodeURL is where the browser is sent to log in. state comes back as
	// a query parameter and nonce inside the ID token; verifier is the PKCE
	// secret whose challenge goes into the URL. fresh asks the provider to
	// authenticate the person now instead of relying on its own session
	// (max_age=0), and to report when it did (auth_time).
	AuthCodeURL(state, nonce, verifier, redirectURL string, fresh bool) string
	// Exchange redeems the authorization code, verifies the ID token
	// (signature, audience, expiry, nonce) and returns its claims.
	// OIDCClaims.AuthTime is taken from the verified token only.
	Exchange(ctx context.Context, code, verifier, nonce, redirectURL string) (OIDCClaims, error)
}

// OIDCProviderConfig registers one provider with the AuthService.
type OIDCProviderConfig struct {
	// ID is the provider's short name in URLs and configuration ([a-z0-9-]).
	ID string
	// Name is shown on the login page ("Continue with <Name>").
	Name     string
	Provider OIDCProvider
	// RedirectURL is this server's callback as registered with the provider.
	// Empty = the URL the transport derives from the request.
	RedirectURL string
	// AutoSignup creates an account on a first login that matches nothing.
	AutoSignup bool
	// LinkByEmail attaches a first login to the existing account with the
	// same email, provided the provider says the email is verified AND the
	// account's own email is verified (domain.User.EmailVerified): a password
	// signup proves nothing about its address, so linking to it would hand
	// the victim's login to whoever registered the address first.
	LinkByEmail bool
	// ReauthWithoutAuthTime accepts, from a provider that never reports
	// auth_time, a login that was asked to be fresh as the proof of a recent
	// authentication (see oidcAuthTime). Off by default: nothing then shows
	// that the provider did ask the person, so its own session — and whoever
	// sits at a browser logged in there — decides.
	ReauthWithoutAuthTime bool
}

// OIDCProviderInfo is what the login page needs to offer a provider.
type OIDCProviderInfo struct {
	ID, Name string
}

// OIDCState is one login attempt's secrets: made by OIDCStart, handed back
// unchanged to OIDCFinish by the transport (which keeps them in a cookie).
type OIDCState struct {
	Provider string
	State    string
	Nonce    string
	Verifier string
	// Fresh records that the attempt asked the provider to authenticate the
	// person anew (OIDCStart with fresh). It matters only for a provider
	// with ReauthWithoutAuthTime (oidcAuthTime), and proves little: the
	// transport keeps it in an unsigned cookie, and the request it stands
	// for travelled through the browser too. A reported auth_time is
	// believed whatever this says; without one, nothing is, by default.
	Fresh bool
	// LinkUserID is set when the attempt attaches the provider to the
	// signed-in user (OIDCStartLink) instead of logging in. The transport
	// keeps the whole state in an unsigned cookie, so nothing in it is
	// proof of anything: this field is only COMPARED with the session's
	// user, and what makes a link attempt genuine is the pending link
	// OIDCStartLink left on the session (Sessions.TakePendingLink).
	LinkUserID string
}

var (
	// ErrOIDCUnknownProvider is returned for a provider id that is not configured.
	ErrOIDCUnknownProvider = errors.New("unknown identity provider")
	// ErrOIDCState is returned when the callback does not belong to the attempt
	// the browser started (missing, expired or mismatching state).
	ErrOIDCState = errors.New("login attempt does not match")
	// ErrOIDCNoAccount is returned when nothing matches the identity and the
	// provider may not create accounts.
	ErrOIDCNoAccount = errors.New("no account for this login")
	// ErrOIDCNoEmail is returned when an account would be created but the
	// provider supplied no email address, which every account needs.
	ErrOIDCNoEmail = errors.New("the identity provider did not supply an email address")
	// ErrOIDCEmailInUse is returned when an account with the identity's email
	// exists but may not be linked automatically: email linking is off, or
	// the account's email was never verified. Its owner logs in with the
	// password and links the provider from the account page (OIDCStartLink).
	ErrOIDCEmailInUse = errors.New("an account with this email already exists")
	// ErrOIDCEmailUnverified is returned when an account would be created
	// from an email the provider has not verified.
	ErrOIDCEmailUnverified = errors.New("the identity provider has not verified this email address")
)

// SignupOpen reports whether password signup is open (ALLOW_SIGNUP).
func (a AuthService) SignupOpen() bool { return !a.SignupDisabled }

// OIDCProviders lists the configured providers in configuration order.
func (a AuthService) OIDCProviders() []OIDCProviderInfo {
	out := make([]OIDCProviderInfo, 0, len(a.OIDC))
	for _, p := range a.OIDC {
		out = append(out, OIDCProviderInfo{ID: p.ID, Name: p.Name})
	}
	return out
}

func (a AuthService) oidcProvider(id string) (OIDCProviderConfig, bool) {
	for _, p := range a.OIDC {
		if p.ID == id {
			return p, true
		}
	}
	return OIDCProviderConfig{}, false
}

// OIDCStart begins a login with provider id: the URL to send the browser to,
// and the attempt's secrets, which the transport must hand back unchanged to
// OIDCFinish. redirectURL is this server's callback as the transport derives
// it; a configured RedirectURL wins over it. fresh asks the provider to
// authenticate the person anew: the login that confirms a sensitive change
// of an account without a password (Confirmation).
func (a AuthService) OIDCStart(id, redirectURL string, fresh bool) (string, OIDCState, error) {
	p, ok := a.oidcProvider(id)
	if !ok {
		return "", OIDCState{}, ErrOIDCUnknownProvider
	}
	st := OIDCState{Provider: id, State: newSessionToken(), Nonce: newSessionToken(), Verifier: newSessionToken(), Fresh: fresh}
	return p.Provider.AuthCodeURL(st.State, st.Nonce, st.Verifier, p.redirect(redirectURL), fresh), st, nil
}

// oidcClockSkew is how far ahead of this server's clock a provider's
// auth_time may be and still count as "now".
const oidcClockSkew = time.Minute

// oidcAuthTime is when a provider login proved who the person is — what the
// new session records (Sessions) and Confirmation later asks about.
//
//   - The provider reports it (auth_time): that time, whether or not the
//     attempt asked for a fresh login. A provider that kept its own session
//     reports an old one, and the login then confirms nothing — which is the
//     point: somebody at an unlocked browser gets through the provider
//     without typing anything.
//   - It reports a time ahead of this server's clock: now within
//     oidcClockSkew, unknown beyond it.
//   - It reports none: unknown. A provider must report it when asked with
//     max_age (OpenID Connect Core 3.1.2.1), so its absence after a fresh
//     attempt means the request was not honoured, or never reached the
//     provider — it travels through the browser, as the attempt's Fresh
//     flag does, and somebody at the browser can drop the one and set the
//     other. Only a provider configured with ReauthWithoutAuthTime, for
//     which that risk was accepted, gets now for a fresh attempt.
func oidcAuthTime(p OIDCProviderConfig, st OIDCState, c OIDCClaims, now time.Time) time.Time {
	switch at := c.AuthTime; {
	case at.IsZero() && st.Fresh && p.ReauthWithoutAuthTime:
		return now
	case at.IsZero():
		return time.Time{}
	case at.After(now.Add(oidcClockSkew)):
		return time.Time{}
	case at.After(now):
		return now
	default:
		return at
	}
}

// OIDCStartLink begins attaching provider id to the signed-in user userID;
// it is OIDCStart with the attempt bound to that user. A linked login is a
// second key to the account, so the user confirms it (Confirmation): a
// stolen session alone must not be able to add one. The confirmed attempt
// is recorded on the confirming session (its state's hash, for
// OIDCLinkAttemptTTL), and OIDCFinishLink links nothing without consuming
// that record — the secrets handed to the transport travel in the browser
// and could be made up. confirm.SessionToken is therefore required, also
// for an account with a password. The transport must call it only from a
// request that proves the session and is not cross-site (a POST under the
// CSRF check): otherwise another site could start a link in the victim's
// browser.
func (a AuthService) OIDCStartLink(ctx context.Context, id, userID string, confirm Confirmation, redirectURL string) (string, OIDCState, error) {
	if userID == "" {
		return "", OIDCState{}, ErrOIDCState
	}
	if _, ok := a.oidcProvider(id); !ok {
		return "", OIDCState{}, ErrOIDCUnknownProvider
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return "", OIDCState{}, err
	}
	if !ok {
		return "", OIDCState{}, ErrOIDCState
	}
	if err := a.reauthenticate(ctx, u, confirm); err != nil {
		return "", OIDCState{}, err
	}
	if confirm.SessionToken == "" { // nowhere to record the attempt
		return "", OIDCState{}, ErrOIDCState
	}
	authURL, st, err := a.OIDCStart(id, redirectURL, false)
	if err != nil {
		return "", OIDCState{}, err
	}
	now := clockOrNow(a.Clock)
	pending, err := a.Sessions.SetPendingLink(ctx, hashSessionToken(confirm.SessionToken), userID,
		hashSessionToken(st.State), now, now.Add(OIDCLinkAttemptTTL))
	if err != nil {
		return "", OIDCState{}, err
	}
	if !pending { // not a live session of this user
		return "", OIDCState{}, ErrOIDCState
	}
	st.LinkUserID = userID
	return authURL, st, nil
}

// OIDCLinkAttemptTTL is how long a confirmed link attempt may take at the
// provider before its callback is refused.
const OIDCLinkAttemptTTL = 10 * time.Minute

// OIDCFinish completes a login: st are the secrets OIDCStart made; state and
// code are what the provider sent back. The identity (provider, subject) is
// resolved to a user — an existing link, else the account with the same
// verified email (LinkByEmail), else a new account (AutoSignup) — and a
// session is started, replacing previousToken as logIn does.
func (a AuthService) OIDCFinish(ctx context.Context, st OIDCState, state, code, redirectURL, previousToken string) (domain.User, string, error) {
	if st.LinkUserID != "" {
		return domain.User{}, "", ErrOIDCState // a link attempt never logs in
	}
	p, claims, err := a.oidcExchange(ctx, st, state, code, redirectURL)
	if err != nil {
		return domain.User{}, "", err
	}
	u, err := a.oidcUser(ctx, p, claims)
	if err != nil {
		return domain.User{}, "", err
	}
	token, err := a.startSession(ctx, u.ID, previousToken, oidcAuthTime(p, st, claims, clockOrNow(a.Clock)))
	if err != nil {
		return domain.User{}, "", err
	}
	// The identity may have been removed between its lookup and the session
	// (UnlinkLogin revokes the user's sessions right after the removal, and
	// this one may have come a moment later): a login through an identity
	// that is no longer the user's must not leave a session behind.
	if still, ok, err := a.Users.ByIdentity(ctx, p.ID, claims.Subject); err != nil || !ok || still.ID != u.ID {
		if rerr := a.Sessions.Revoke(ctx, hashSessionToken(token)); rerr != nil {
			return domain.User{}, "", rerr
		}
		if err != nil {
			return domain.User{}, "", err
		}
		return domain.User{}, "", ErrOIDCState
	}
	a.audit(ctx, u.ID, AuditLoggedInProvider, p.ID)
	return u, token, nil
}

// OIDCFinishLink completes an attempt OIDCStartLink began: the asserted
// identity is linked to the user of sessionToken, the session the callback
// arrived with. That session must be the one the attempt was confirmed in
// and still hold its pending link for this state — which is consumed here,
// before the code is redeemed, so an attempt links at most once and a
// made-up attempt (ErrOIDCState) never does. An identity linked to another
// user is ErrIdentityTaken; one already linked to this user is fine. A
// verified email equal to the account's marks the account's email verified.
// The session is left as it is. It returns the user linked to.
func (a AuthService) OIDCFinishLink(ctx context.Context, st OIDCState, state, code, redirectURL, sessionToken string) (string, error) {
	sessionUserID, ok, err := a.Authenticate(ctx, sessionToken)
	if err != nil {
		return "", err
	}
	if !ok || st.LinkUserID == "" ||
		subtle.ConstantTimeCompare([]byte(st.LinkUserID), []byte(sessionUserID)) != 1 ||
		st.State == "" || subtle.ConstantTimeCompare([]byte(state), []byte(st.State)) != 1 {
		return "", ErrOIDCState
	}
	confirmed, err := a.Sessions.TakePendingLink(ctx, hashSessionToken(sessionToken), sessionUserID,
		hashSessionToken(state), clockOrNow(a.Clock))
	if err != nil {
		return "", err
	}
	if !confirmed {
		return "", ErrOIDCState
	}
	return sessionUserID, a.linkAsserted(ctx, st, state, code, redirectURL, sessionUserID, sessionToken)
}

// OIDCAbandonLink ends the link attempt of state that sessionToken's holder
// confirmed, without linking: what the transport calls when the provider
// answers with an error (the person cancelled there). The confirmation must
// not stay usable for the rest of its time by whoever opens the provider's
// page again. Nothing to end is no error.
func (a AuthService) OIDCAbandonLink(ctx context.Context, state, sessionToken string) error {
	userID, ok, err := a.Authenticate(ctx, sessionToken)
	if err != nil || !ok || state == "" {
		return err
	}
	_, err = a.Sessions.TakePendingLink(ctx, hashSessionToken(sessionToken), userID, hashSessionToken(state), clockOrNow(a.Clock))
	return err
}

// undoLinkUnlessLive is the last step of a link. The round trip to the
// provider took time: if the session was revoked meanwhile — a password
// change or reset, a removed login, the operator's unlink-logins: somebody
// cleaning up after an intruder — the link must not survive that cleanup. It
// is removed again (unless it was there before, keep) and the attempt
// answers ErrOIDCState. Two things are accepted: the store refusing to
// remove it as the account's last usable login (ErrLastLogin — an account
// without a password whose other logins are all at providers no longer
// configured; taking the link back would lock it out), and a login through
// the new identity in the instant before the undo.
func (a AuthService) undoLinkUnlessLive(ctx context.Context, sessionToken, userID, provider, subject string, keep bool) error {
	_, live, err := a.Authenticate(ctx, sessionToken)
	if err == nil && live {
		return nil
	}
	if !keep {
		if _, uerr := a.Users.UnlinkIdentity(ctx, userID, provider, subject, a.oidcProviderIDs()); uerr != nil && !errors.Is(uerr, ErrLastLogin) {
			return uerr
		}
	}
	if err != nil {
		return err
	}
	return ErrOIDCState
}

// linkAsserted redeems the code of a confirmed link attempt and links the
// identity it asserts to sessionUserID.
func (a AuthService) linkAsserted(ctx context.Context, st OIDCState, state, code, redirectURL, sessionUserID, sessionToken string) error {
	p, claims, err := a.oidcExchange(ctx, st, state, code, redirectURL)
	if err != nil {
		return err
	}
	u, ok, err := a.Users.ByID(ctx, sessionUserID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOIDCState
	}
	email := domain.NormalizeEmail(claims.Email)
	before, had, err := a.Users.ByIdentity(ctx, p.ID, claims.Subject)
	if err != nil {
		return err
	}
	had = had && before.ID == u.ID // linked already: nothing below may remove it
	if err := a.Users.LinkIdentity(ctx, u.ID, p.ID, claims.Subject, email); err != nil {
		return err
	}
	if err := a.undoLinkUnlessLive(ctx, sessionToken, u.ID, p.ID, claims.Subject, had); err != nil {
		return err
	}
	if !had {
		a.audit(ctx, u.ID, AuditLoginLinked, p.ID)
	}
	if claims.EmailVerified && email != "" && email == u.Email && !u.EmailVerified {
		return a.Users.MarkEmailVerified(ctx, u.ID)
	}
	return nil
}

// LinkedProviders lists the configured providers the user has an identity at.
func (a AuthService) LinkedProviders(ctx context.Context, userID string) ([]string, error) {
	linked, err := a.Users.LinkedProviders(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(linked))
	for _, id := range linked {
		if _, ok := a.oidcProvider(id); ok {
			out = append(out, id)
		}
	}
	return out, nil
}

// LinkedLogin is one external login of an account, as its owner sees it.
type LinkedLogin struct {
	domain.Identity
	// ProviderName is the configured provider's display name; "" when the
	// provider is no longer configured (the login cannot be used then, but
	// it is still listed, and can be removed).
	ProviderName string
}

// LinkedLogins lists every external login linked to the user, including
// several at one provider and those at providers no longer configured: the
// owner must be able to see each key to the account.
func (a AuthService) LinkedLogins(ctx context.Context, userID string) ([]LinkedLogin, error) {
	ids, err := a.Users.Identities(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]LinkedLogin, 0, len(ids))
	for _, id := range ids {
		p, _ := a.oidcProvider(id.Provider)
		out = append(out, LinkedLogin{Identity: id, ProviderName: p.Name})
	}
	return out, nil
}

// UnlinkLogin removes the external login (provider, subject) from the user,
// confirmed like every sensitive change (Confirmation), and reports whether
// there was one to remove. ErrLastLogin when it
// is the only way left to log in (no password, no other login at a
// configured provider).
//
// Whoever logged in through the removed login may still hold a session, so
// every session of the user is revoked; the returned token is a fresh one
// for the caller, as after a password change.
//
// It is idempotent: what holds afterwards is that (provider, subject) does
// not open this account and that no older session exists. A login that is
// not (or no longer) the user's is therefore no error — the sessions are
// revoked all the same, so a call that removed the login but failed before
// revoking is completed by repeating it. Nothing of another user's is
// touched, and the answer does not tell whether the login existed.
func (a AuthService) UnlinkLogin(ctx context.Context, userID string, confirm Confirmation, provider, subject string) (token string, removed bool, err error) {
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, ErrInvalidCredentials
	}
	if err := a.reauthenticate(ctx, u, confirm); err != nil {
		return "", false, err
	}
	// What the caller's new session records: a password was checked just
	// now; without one, the login that confirmed this call — the session is
	// replaced, the login is not repeated, so the window does not start over.
	authAt := clockOrNow(a.Clock)
	if u.PasswordHash == "" {
		if authAt, err = a.sessionAuthTime(ctx, u.ID, confirm.SessionToken); err != nil {
			return "", false, err
		}
	}
	removed, err = a.Users.UnlinkIdentity(ctx, userID, provider, subject, a.oidcProviderIDs())
	if err != nil {
		return "", false, err
	}
	if removed {
		a.audit(ctx, userID, AuditLoginUnlinked, provider)
	}
	if err := a.Sessions.RevokeUser(ctx, userID); err != nil {
		return "", removed, err
	}
	token, err = a.startSession(ctx, userID, "", authAt)
	return token, removed, err
}

func (a AuthService) oidcProviderIDs() []string {
	out := make([]string, 0, len(a.OIDC))
	for _, p := range a.OIDC {
		out = append(out, p.ID)
	}
	return out
}

// oidcExchange checks that the callback belongs to the attempt st and
// redeems the code: the provider and the claims it asserts.
func (a AuthService) oidcExchange(ctx context.Context, st OIDCState, state, code, redirectURL string) (OIDCProviderConfig, OIDCClaims, error) {
	p, ok := a.oidcProvider(st.Provider)
	if !ok {
		return OIDCProviderConfig{}, OIDCClaims{}, ErrOIDCUnknownProvider
	}
	if st.State == "" || subtle.ConstantTimeCompare([]byte(state), []byte(st.State)) != 1 {
		return OIDCProviderConfig{}, OIDCClaims{}, ErrOIDCState
	}
	claims, err := p.Provider.Exchange(ctx, code, st.Verifier, st.Nonce, p.redirect(redirectURL))
	if err != nil {
		return OIDCProviderConfig{}, OIDCClaims{}, fmt.Errorf("%s: %w", p.ID, err)
	}
	if claims.Subject == "" {
		return OIDCProviderConfig{}, OIDCClaims{}, fmt.Errorf("%s: ID token without a subject", p.ID)
	}
	return p, claims, nil
}

func (p OIDCProviderConfig) redirect(derived string) string {
	if p.RedirectURL != "" {
		return p.RedirectURL
	}
	return derived
}

// oidcUser maps an asserted identity to a user, linking or creating one as the
// provider's configuration allows:
//
//  1. the user the identity is already linked to;
//  2. with a verified email that an account already has: that account, if
//     LinkByEmail is on and the account's email is verified too — otherwise
//     ErrOIDCEmailInUse (its owner links the provider from the account page);
//  3. a new account (AutoSignup), which needs a verified email: an unverified
//     one would let a provider with self-service signup claim any address.
func (a AuthService) oidcUser(ctx context.Context, p OIDCProviderConfig, c OIDCClaims) (domain.User, error) {
	if u, ok, err := a.Users.ByIdentity(ctx, p.ID, c.Subject); err != nil || ok {
		return u, err
	}
	email := domain.NormalizeEmail(c.Email)
	if email != "" && c.EmailVerified {
		u, ok, err := a.Users.ByEmail(ctx, email)
		if err != nil {
			return domain.User{}, err
		}
		if ok {
			return a.oidcLinkByEmail(ctx, p, c, u, email)
		}
	}
	return a.oidcSignup(ctx, p, c, email)
}

// oidcLinkByEmail attaches the identity to u, the account with the verified
// email the provider asserted — only when the provider allows it and u's own
// email is verified too.
func (a AuthService) oidcLinkByEmail(ctx context.Context, p OIDCProviderConfig, c OIDCClaims, u domain.User, email string) (domain.User, error) {
	if !p.LinkByEmail || !u.EmailVerified {
		return domain.User{}, ErrOIDCEmailInUse
	}
	if err := a.Users.LinkIdentity(ctx, u.ID, p.ID, c.Subject, email); err != nil {
		return u, err
	}
	// The one link nobody confirmed in a session: the owner must see it,
	// whatever becomes of the login it happened in.
	a.audit(ctx, u.ID, AuditLoginLinked, p.ID)
	return u, nil
}

// oidcSignup creates an account for an identity that matches none, if the
// provider may (AutoSignup) and vouches for its email.
func (a AuthService) oidcSignup(ctx context.Context, p OIDCProviderConfig, c OIDCClaims, email string) (domain.User, error) {
	switch {
	case !p.AutoSignup:
		return domain.User{}, ErrOIDCNoAccount
	case email == "":
		return domain.User{}, ErrOIDCNoEmail
	case !c.EmailVerified:
		return domain.User{}, ErrOIDCEmailUnverified
	}
	// No password: the account logs in through the provider until the person
	// sets one (ChangePassword then asks for a recent login instead of the
	// current password, see Confirmation).
	u, err := a.Users.Create(ctx, email, "")
	if errors.Is(err, ErrEmailTaken) {
		return domain.User{}, ErrOIDCEmailInUse
	}
	if err != nil {
		return domain.User{}, err
	}
	a.audit(ctx, u.ID, AuditSignedUp, p.ID) // it exists, whatever follows
	if err := a.Users.MarkEmailVerified(ctx, u.ID); err != nil {
		return domain.User{}, err
	}
	u.EmailVerified = true
	return u, a.Users.LinkIdentity(ctx, u.ID, p.ID, c.Subject, email)
}
