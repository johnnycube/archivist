package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// fakeIDP is an app.OIDCProvider that hands out fixed claims and records what
// it was asked.
type fakeIDP struct {
	claims   app.OIDCClaims
	err      error
	fresh    bool // what the last AuthCodeURL was asked
	exchange struct{ code, verifier, nonce, redirect string }
}

func (f *fakeIDP) AuthCodeURL(state, nonce, verifier, redirectURL string, fresh bool) string {
	f.fresh = fresh
	return "https://idp.example/auth?state=" + state + "&nonce=" + nonce + "&v=" + verifier + "&r=" + redirectURL
}

func (f *fakeIDP) Exchange(_ context.Context, code, verifier, nonce, redirectURL string) (app.OIDCClaims, error) {
	f.exchange.code, f.exchange.verifier, f.exchange.nonce, f.exchange.redirect = code, verifier, nonce, redirectURL
	return f.claims, f.err
}

func newOIDCApp(t *testing.T, idp *fakeIDP, cfg app.OIDCProviderConfig) (*app.App, *memory.Store) {
	t.Helper()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	cfg.ID, cfg.Name, cfg.Provider = "idp", "Example IdP", idp
	return app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{}, OIDC: []app.OIDCProviderConfig{cfg},
	}), store
}

// start runs OIDCStart and returns the state the browser would carry.
func start(t *testing.T, a *app.App) app.OIDCState {
	t.Helper()
	u, st, err := a.Auth.OIDCStart("idp", "https://app.example/cb", false)
	if err != nil || u == "" || st.State == "" || st.Nonce == "" || st.Verifier == "" {
		t.Fatalf("OIDCStart = %q, %+v, %v", u, st, err)
	}
	return st
}

func TestOIDCFirstLoginCreatesAccountAndSession(t *testing.T) {
	// The provider says the person authenticated just now.
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "New@Example.com", EmailVerified: true, AuthTime: time.Now().Add(-time.Second)}}
	a, store := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: true, LinkByEmail: true})
	st := start(t, a)
	u, token, err := a.Auth.OIDCFinish(context.Background(), st, st.State, "code-1", "https://app.example/cb", "")
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "new@example.com" || u.PasswordHash != "" || !u.EmailVerified {
		t.Errorf("user = %+v", u)
	}
	if idp.exchange.code != "code-1" || idp.exchange.verifier != st.Verifier || idp.exchange.nonce != st.Nonce || idp.exchange.redirect != "https://app.example/cb" {
		t.Errorf("exchange got %+v", idp.exchange)
	}
	if got, ok, _ := a.Auth.CurrentUser(context.Background(), token); !ok || got.ID != u.ID {
		t.Errorf("session does not resolve to the user: %+v, %v", got, ok)
	}
	if linked, ok, _ := store.Users.ByIdentity(context.Background(), "idp", "s1"); !ok || linked.ID != u.ID {
		t.Error("identity not linked to the new user")
	}
	// Second login: the link is used, no new account.
	again, _, err := a.Auth.OIDCFinish(context.Background(), st, st.State, "code-2", "https://app.example/cb", "")
	if err != nil || again.ID != u.ID {
		t.Errorf("second login = %+v, %v; want the same user", again, err)
	}
	// The account has no password: a password login must fail, and setting a
	// first password is confirmed by the login just made, not by a password.
	if _, _, err := a.Auth.LogInGuarded(context.Background(), u.Email, "", "", ""); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("password login to a password-less account = %v; want ErrInvalidCredentials", err)
	}
	if _, err := a.Auth.ChangePassword(context.Background(), u.ID, app.Confirmation{SessionToken: token}, "a-first-password"); err != nil {
		t.Errorf("setting a first password = %v", err)
	}
	if _, _, err := a.Auth.LogInGuarded(context.Background(), u.Email, "a-first-password", "", ""); err != nil {
		t.Errorf("password login after setting one = %v", err)
	}
}

// An OIDC login is attached to an existing account by email only when the
// provider verified the address AND the account's own email is verified.
// A password signup proves nothing about its address: linking to it would
// hand the victim's first provider login to whoever registered the address
// (account pre-hijacking).
func TestOIDCLinksByEmailOnlyToVerifiedAccounts(t *testing.T) {
	for _, tc := range []struct {
		name            string
		claimVerified   bool
		accountVerified bool
		link            bool
		wantErr         error
	}{
		{"verified claim, verified account: links", true, true, true, nil},
		{"password signup is never linked by email", true, false, true, app.ErrOIDCEmailInUse},
		{"unverified claim does not link", false, true, true, app.ErrOIDCEmailUnverified},
		{"linking disabled", true, true, false, app.ErrOIDCEmailInUse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: tc.claimVerified}}
			a, store := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: true, LinkByEmail: tc.link})
			existing, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
			if err != nil {
				t.Fatal(err)
			}
			if tc.accountVerified {
				if err := store.Users.MarkEmailVerified(ctx, existing.ID); err != nil {
					t.Fatal(err)
				}
			}
			st := start(t, a)
			u, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "https://app.example/cb", "")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			_, linked, _ := store.Users.ByIdentity(ctx, "idp", "s1")
			if tc.wantErr == nil && (u.ID != existing.ID || !linked) {
				t.Errorf("logged in as %s (linked %v), want the existing account %s", u.ID, linked, existing.ID)
			}
			if tc.wantErr != nil && linked {
				t.Error("identity linked although the login was refused")
			}
		})
	}
}

func TestOIDCAutoSignupNeedsAVerifiedEmail(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "new@example.com"}}
	a, store := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: true, LinkByEmail: true})
	st := start(t, a)
	if _, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "r", ""); !errors.Is(err, app.ErrOIDCEmailUnverified) {
		t.Fatalf("unverified email = %v; want ErrOIDCEmailUnverified", err)
	}
	if _, ok, _ := store.Users.ByEmail(ctx, "new@example.com"); ok {
		t.Error("an account was created from an unverified email")
	}
	idp.claims.EmailVerified = true
	u, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "r", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, _, _ := store.Users.ByID(ctx, u.ID); !got.EmailVerified || !u.EmailVerified {
		t.Errorf("account created from a verified email is not marked verified: %+v", got)
	}
}

// startLink runs OIDCStartLink for userID, whose password is "password123",
// confirmed in the session token.
func startLink(t *testing.T, a *app.App, userID, token string) app.OIDCState {
	t.Helper()
	u, st, err := a.Auth.OIDCStartLink(context.Background(), "idp", userID, app.Confirmation{Password: "password123", SessionToken: token}, "https://app.example/cb")
	if err != nil || u == "" || st.LinkUserID != userID || st.State == "" {
		t.Fatalf("OIDCStartLink = %q, %+v, %v", u, st, err)
	}
	return st
}

func TestOIDCLinkFromSession(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "ME@example.com", EmailVerified: true}}
	a, store := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: false, LinkByEmail: false})
	me, myToken, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	other, otherToken, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	finish := func(st app.OIDCState, state, token string) error {
		_, err := a.Auth.OIDCFinishLink(ctx, st, state, "c", "r", token)
		return err
	}

	st := startLink(t, a, me.ID, myToken)
	// The attempt is bound to the session it was confirmed in.
	if err := finish(st, st.State, otherToken); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("finishing as another user = %v; want ErrOIDCState", err)
	}
	if err := finish(st, st.State, ""); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("finishing without a session = %v; want ErrOIDCState", err)
	}
	if err := finish(st, "forged", myToken); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("wrong state = %v; want ErrOIDCState", err)
	}
	// A link attempt never logs in; a login attempt never links.
	if _, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "r", ""); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("link attempt finished as a login = %v; want ErrOIDCState", err)
	}
	login := start(t, a)
	if err := finish(login, login.State, myToken); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("login attempt finished as a link = %v; want ErrOIDCState", err)
	}
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", "", app.Confirmation{Password: "password123", SessionToken: myToken}, "r"); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("OIDCStartLink without a user = %v; want ErrOIDCState", err)
	}
	if _, ok, _ := store.Users.ByIdentity(ctx, "idp", "s1"); ok {
		t.Fatal("a refused attempt linked the identity")
	}

	// None of the refusals above used the attempt up.
	uid, err := a.Auth.OIDCFinishLink(ctx, st, st.State, "c", "r", myToken)
	if err != nil || uid != me.ID {
		t.Fatalf("OIDCFinishLink = %q, %v; want me", uid, err)
	}
	if u, ok, _ := store.Users.ByIdentity(ctx, "idp", "s1"); !ok || u.ID != me.ID || !u.EmailVerified {
		t.Errorf("after linking: ByIdentity = %+v, %v; want me, email verified", u, ok)
	}
	if got, err := a.Auth.LinkedProviders(ctx, me.ID); err != nil || len(got) != 1 || got[0] != "idp" {
		t.Errorf("LinkedProviders = %v, %v", got, err)
	}
	// The provider now logs me in, although email linking and signup are off.
	login = start(t, a)
	if u, _, err := a.Auth.OIDCFinish(ctx, login, login.State, "c", "r", ""); err != nil || u.ID != me.ID {
		t.Errorf("login through the linked provider = %+v, %v", u, err)
	}
	// Linking the same identity again is fine; to another user it is not.
	st = startLink(t, a, me.ID, myToken)
	if err := finish(st, st.State, myToken); err != nil {
		t.Errorf("relinking = %v", err)
	}
	st2 := startLink(t, a, other.ID, otherToken)
	if err := finish(st2, st2.State, otherToken); !errors.Is(err, app.ErrIdentityTaken) {
		t.Errorf("linking my identity to another user = %v; want ErrIdentityTaken", err)
	}
	// A provider email that is not the account's does not verify the account.
	idp.claims = app.OIDCClaims{Subject: "s2", Email: "someone-else@example.com", EmailVerified: true}
	st2 = startLink(t, a, other.ID, otherToken)
	if err := finish(st2, st2.State, otherToken); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := store.Users.ByID(ctx, other.ID); u.EmailVerified {
		t.Error("a different provider email verified the account's email")
	}
}

// What the browser carries is not proof of a confirmed attempt: only an
// attempt OIDCStartLink recorded on the session links, and only once.
func TestOIDCLinkNeedsTheAttemptTheServerRecorded(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "attacker", Email: "attacker@example.com", EmailVerified: true}}
	a, store, clock := newOIDCClockApp(t, idp, app.OIDCProviderConfig{})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	finish := func(st app.OIDCState, token string) error {
		_, err := a.Auth.OIDCFinishLink(ctx, st, st.State, "c", "r", token)
		return err
	}
	linked := func() int {
		ids, err := store.Users.Identities(ctx, me.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(ids)
	}

	// The holder of a session makes up a whole attempt, naming the session's
	// user: no password was given, nothing was recorded, nothing is linked.
	forged := app.OIDCState{Provider: "idp", State: "made-up-state", Nonce: "n", Verifier: "v", LinkUserID: me.ID}
	if err := finish(forged, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("a made-up attempt = %v; want ErrOIDCState", err)
	}
	// A refused start records nothing either.
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "wrong-password", SessionToken: token}, "r"); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Fatalf("start with a wrong password = %v", err)
	}
	if err := finish(forged, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("a made-up attempt after a refused start = %v; want ErrOIDCState", err)
	}
	// The password alone, without the session to record the attempt on, starts none.
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "password123"}, "r"); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("start without a session = %v; want ErrOIDCState", err)
	}
	_, otherToken, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "password123", SessionToken: otherToken}, "r"); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("start with another account's session = %v; want ErrOIDCState", err)
	}

	// A real attempt: another state than the recorded one does not ride on it,
	genuine := startLink(t, a, me.ID, token)
	other := genuine
	other.State = "another-state"
	if err := finish(other, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("another state beside a recorded attempt = %v; want ErrOIDCState", err)
	}
	// a second session of the same user does not either,
	_, second, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(genuine, second); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("the attempt in another session of the user = %v; want ErrOIDCState", err)
	}
	// and a newer attempt replaces it.
	newer := startLink(t, a, me.ID, token)
	if err := finish(genuine, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("a replaced attempt = %v; want ErrOIDCState", err)
	}
	if linked() != 0 {
		t.Fatal("a refused attempt linked an identity")
	}
	// It expires,
	clock.Advance(app.OIDCLinkAttemptTTL)
	if err := finish(newer, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("an expired attempt = %v; want ErrOIDCState", err)
	}
	// and it links once: also when the provider then fails, it is used up.
	st := startLink(t, a, me.ID, token)
	idp.err = errors.New("provider is down")
	if err := finish(st, token); err == nil || errors.Is(err, app.ErrOIDCState) {
		t.Errorf("provider failure = %v; want its error", err)
	}
	idp.err = nil
	if err := finish(st, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("the attempt again after a failure = %v; want ErrOIDCState", err)
	}
	st = startLink(t, a, me.ID, token)
	if err := finish(st, token); err != nil {
		t.Fatal(err)
	}
	if err := finish(st, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("the same attempt twice = %v; want ErrOIDCState", err)
	}
	if linked() != 1 {
		t.Errorf("identities = %d; want the one confirmed link", linked())
	}

	// Cancelled at the provider: the confirmation is used up all the same.
	st = startLink(t, a, me.ID, token)
	if err := a.Auth.OIDCAbandonLink(ctx, "another-state", token); err != nil {
		t.Fatal(err)
	}
	if err := a.Auth.OIDCAbandonLink(ctx, st.State, otherToken); err != nil {
		t.Fatal(err)
	}
	if err := a.Auth.OIDCAbandonLink(ctx, st.State, ""); err != nil {
		t.Fatal(err)
	}
	// (None of those was this attempt of this session: it is still there.)
	if err := a.Auth.OIDCAbandonLink(ctx, st.State, token); err != nil {
		t.Fatal(err)
	}
	idp.claims.Subject = "after-cancelling"
	if err := finish(st, token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("an abandoned attempt = %v; want ErrOIDCState", err)
	}
	if linked() != 1 {
		t.Errorf("identities = %d; an abandoned attempt linked one", linked())
	}
}

// revokingIDP is a provider during whose code exchange the user's sessions
// are revoked: a password reset or an unlink while a link attempt is out.
type revokingIDP struct {
	*fakeIDP
	revoke func()
}

func (r *revokingIDP) Exchange(ctx context.Context, code, verifier, nonce, redirectURL string) (app.OIDCClaims, error) {
	r.revoke()
	return r.fakeIDP.Exchange(ctx, code, verifier, nonce, redirectURL)
}

func TestOIDCLinkDoesNotSurviveASessionRevokedMeanwhile(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	idp := &revokingIDP{fakeIDP: &fakeIDP{claims: app.OIDCClaims{Subject: "intruder", Email: "x@example.com", EmailVerified: true}}}
	a := app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{},
		OIDC: []app.OIDCProviderConfig{{ID: "idp", Name: "IdP", Provider: idp}},
	})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	idp.revoke = func() {
		if err := a.Admin.ResetPassword(ctx, "me@example.com", "a-new-password-1"); err != nil {
			t.Fatal(err)
		}
	}
	_, st, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "password123", SessionToken: token}, "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auth.OIDCFinishLink(ctx, st, st.State, "c", "r", token); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("link finished after the session was revoked = %v; want ErrOIDCState", err)
	}
	if ids, _ := store.Users.Identities(ctx, me.ID); len(ids) != 0 {
		t.Errorf("the link survived the password reset: %+v", ids)
	}
}

// The undo takes back only what the attempt added: a login the account had
// before stays, whatever happens to the session.
func TestOIDCRelinkOvertakenByARevocationKeepsTheLoginThatWasThere(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	idp := &revokingIDP{fakeIDP: &fakeIDP{claims: app.OIDCClaims{Subject: "mine", Email: "me@example.com", EmailVerified: true}}, revoke: func() {}}
	a := app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{},
		OIDC: []app.OIDCProviderConfig{{ID: "idp", Name: "IdP", Provider: idp}},
	})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	link := func() error {
		_, st, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "password123", SessionToken: token}, "r")
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.Auth.OIDCFinishLink(ctx, st, st.State, "c", "r", token)
		return err
	}
	if err := link(); err != nil {
		t.Fatal(err)
	}
	idp.revoke = func() {
		if err := store.Sessions.RevokeUser(ctx, me.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := link(); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("relink overtaken by a revocation = %v; want ErrOIDCState", err)
	}
	if ids, _ := store.Users.Identities(ctx, me.ID); len(ids) != 1 || ids[0].Subject != "mine" {
		t.Errorf("identities = %+v; want the login that was there before", ids)
	}
}

func TestOIDCRefusals(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: true}}
	a, _ := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: false})
	st := start(t, a)
	ctx := context.Background()
	if _, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "r", ""); !errors.Is(err, app.ErrOIDCNoAccount) {
		t.Errorf("auto-signup off = %v; want ErrOIDCNoAccount", err)
	}
	if _, _, err := a.Auth.OIDCFinish(ctx, st, "other-state", "c", "r", ""); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("wrong state = %v; want ErrOIDCState", err)
	}
	if _, _, err := a.Auth.OIDCFinish(ctx, app.OIDCState{Provider: "idp"}, "", "c", "r", ""); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("empty state = %v; want ErrOIDCState", err)
	}
	if _, _, err := a.Auth.OIDCStart("nope", "r", false); !errors.Is(err, app.ErrOIDCUnknownProvider) {
		t.Errorf("unknown provider = %v", err)
	}
	idp.err = errors.New("invalid_grant")
	if _, _, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "r", ""); err == nil || errors.Is(err, app.ErrOIDCNoAccount) {
		t.Errorf("provider failure = %v; want it reported", err)
	}
	idp.err = nil
	idp.claims = app.OIDCClaims{Subject: "s2"}
	b, _ := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: true})
	st = start(t, b)
	if _, _, err := b.Auth.OIDCFinish(ctx, st, st.State, "c", "r", ""); !errors.Is(err, app.ErrOIDCNoEmail) {
		t.Errorf("no email = %v; want ErrOIDCNoEmail", err)
	}
}

func TestOIDCConfiguredRedirectWinsAndProvidersAreListed(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: true}}
	a, _ := newOIDCApp(t, idp, app.OIDCProviderConfig{AutoSignup: true, RedirectURL: "https://public.example/api/auth/oidc/idp/callback"})
	u, st, err := a.Auth.OIDCStart("idp", "http://internal/cb", false)
	if err != nil || !contains(u, "r=https://public.example/api/auth/oidc/idp/callback") {
		t.Errorf("auth url = %q, %v; want the configured redirect", u, err)
	}
	if _, _, err := a.Auth.OIDCFinish(context.Background(), st, st.State, "c", "http://internal/cb", ""); err != nil {
		t.Fatal(err)
	}
	if idp.exchange.redirect != "https://public.example/api/auth/oidc/idp/callback" {
		t.Errorf("exchange redirect = %q", idp.exchange.redirect)
	}
	if got := a.Auth.OIDCProviders(); len(got) != 1 || got[0].ID != "idp" || got[0].Name != "Example IdP" {
		t.Errorf("OIDCProviders = %+v", got)
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0) }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// newOIDCClockApp is an app with one provider ("idp") and a settable clock.
func newOIDCClockApp(t *testing.T, idp *fakeIDP, cfg app.OIDCProviderConfig) (*app.App, *memory.Store, *fakeClock) {
	t.Helper()
	store := memory.NewStore(memory.Options{SessionTTL: 24 * time.Hour})
	clock := newFakeClock()
	cfg.ID, cfg.Name, cfg.Provider = "idp", "Example IdP", idp
	return app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Attempts: store.Attempts, Hasher: crypto.Hasher{},
		OIDC: []app.OIDCProviderConfig{cfg}, Clock: clock.Now,
	}), store, clock
}

func TestLinkingALoginNeedsThePassword(t *testing.T) {
	ctx := context.Background()
	a, store, _ := newOIDCClockApp(t, &fakeIDP{}, app.OIDCProviderConfig{})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	// The session, however fresh, is not the confirmation of an account that
	// has a password.
	for _, c := range []app.Confirmation{{}, {SessionToken: token}, {Password: "wrong-password", SessionToken: token}} {
		if u, st, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, c, "r"); !errors.Is(err, app.ErrInvalidCredentials) || u != "" || st.State != "" {
			t.Errorf("OIDCStartLink(%+v) = %q, %+v, %v; want ErrInvalidCredentials and no attempt", c, u, st, err)
		}
	}
	if _, _, err := a.Auth.OIDCStartLink(ctx, "nope", me.ID, app.Confirmation{Password: "password123"}, "r"); !errors.Is(err, app.ErrOIDCUnknownProvider) {
		t.Errorf("unknown provider = %v; want ErrOIDCUnknownProvider", err)
	}
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", "00000000-0000-4000-8000-000000000000", app.Confirmation{Password: "password123"}, "r"); !errors.Is(err, app.ErrOIDCState) {
		t.Errorf("unknown user = %v; want ErrOIDCState", err)
	}
	// Wrong passwords are counted: the link is no way to guess the password.
	for range app.MaxReauthFailures {
		_, _, _ = a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "wrong-password"}, "r")
	}
	var throttled *app.TooManyAttemptsError
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", me.ID, app.Confirmation{Password: "password123"}, "r"); !errors.As(err, &throttled) {
		t.Errorf("after %d wrong passwords = %v; want a TooManyAttemptsError", app.MaxReauthFailures, err)
	}
	if ids, _ := store.Users.Identities(ctx, me.ID); len(ids) != 0 {
		t.Errorf("identities = %+v", ids)
	}
}

// providerLogin logs in through the fake provider, which reports authTime as
// the moment the person authenticated there (zero = it reports none), and
// returns the session. fresh is OIDCStart's.
func providerLogin(t *testing.T, a *app.App, idp *fakeIDP, authTime time.Time, fresh bool) (userID, token string) {
	t.Helper()
	idp.claims.AuthTime = authTime
	u, st, err := a.Auth.OIDCStart("idp", "https://app.example/cb", fresh)
	if err != nil || u == "" || idp.fresh != fresh || st.Fresh != fresh {
		t.Fatalf("OIDCStart(fresh=%v) = %q, %+v, %v (provider asked fresh=%v)", fresh, u, st, err, idp.fresh)
	}
	user, token, err := a.Auth.OIDCFinish(context.Background(), st, st.State, "code", "https://app.example/cb", "")
	if err != nil {
		t.Fatal(err)
	}
	return user.ID, token
}

func TestPasswordlessAccountConfirmsByARecentLogin(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "sso@example.com", EmailVerified: true}}
	a, store, clock := newOIDCClockApp(t, idp, app.OIDCProviderConfig{AutoSignup: true})
	uid, token := providerLogin(t, a, idp, clock.Now(), false)
	_, otherToken, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}

	// Every sensitive change, tried with a given confirmation.
	changes := map[string]func(c app.Confirmation) error{
		"ChangePassword": func(c app.Confirmation) error {
			_, err := a.Auth.ChangePassword(ctx, uid, c, "a-first-password")
			return err
		},
		"DeleteAccount": func(c app.Confirmation) error { return a.Auth.DeleteAccount(ctx, uid, c) },
		"OIDCStartLink": func(c app.Confirmation) error {
			_, _, err := a.Auth.OIDCStartLink(ctx, "idp", uid, c, "r")
			return err
		},
		"UnlinkLogin": func(c app.Confirmation) error {
			_, _, err := a.Auth.UnlinkLogin(ctx, uid, c, "idp", "s1")
			return err
		},
	}
	refused := func(when string, c app.Confirmation) {
		t.Helper()
		for name, change := range changes {
			if err := change(c); !errors.Is(err, app.ErrReauthRequired) {
				t.Errorf("%s, %s = %v; want ErrReauthRequired", when, name, err)
			}
		}
		if u, ok, _ := store.Users.ByID(ctx, uid); !ok || u.PasswordHash != "" {
			t.Fatalf("%s: a refused change had an effect: %+v, %v", when, u, ok)
		}
		if ids, _ := store.Users.Identities(ctx, uid); len(ids) != 1 {
			t.Fatalf("%s: a refused change touched the logins: %+v", when, ids)
		}
	}
	// What does not prove a recent login of THIS account: no session, a
	// made-up one, somebody else's (fresh) one, and any password at all.
	refused("without a session", app.Confirmation{})
	refused("with a password only", app.Confirmation{Password: "anything-at-all"})
	refused("with an unknown session", app.Confirmation{SessionToken: "not-a-session"})
	refused("with another account's session", app.Confirmation{SessionToken: otherToken})

	// The window: still inside at its last instant, outside just after.
	clock.Advance(app.ReauthWindow)
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", uid, app.Confirmation{SessionToken: token}, "r"); err != nil {
		t.Errorf("at the end of the window = %v; want it confirmed", err)
	}
	clock.Advance(time.Second)
	refused("after the window", app.Confirmation{SessionToken: token})
	if _, ok, _ := a.Auth.Authenticate(ctx, token); !ok {
		t.Error("the session itself must outlive the window")
	}

	// A new session is not a new login: what counts is when the PROVIDER
	// authenticated the person. Its own session lets them through silently…
	longAgo := clock.Now().Add(-time.Hour)
	_, token = providerLogin(t, a, idp, longAgo, false)
	refused("after a silent provider login", app.Confirmation{SessionToken: token})
	// …also when a fresh login was asked for and the provider ignored that.
	_, token = providerLogin(t, a, idp, longAgo, true)
	refused("after a provider that ignored max_age", app.Confirmation{SessionToken: token})
	// A provider that does not say when confirms nothing — also when a fresh
	// login was asked for: the claim is mandatory then, and both the request
	// and the attempt's flag passed through the browser.
	_, token = providerLogin(t, a, idp, time.Time{}, false)
	refused("after a login without auth_time", app.Confirmation{SessionToken: token})
	_, token = providerLogin(t, a, idp, time.Time{}, true)
	refused("after a fresh login without auth_time", app.Confirmation{SessionToken: token})
	// A time from the future (beyond clock skew) is not believed.
	_, token = providerLogin(t, a, idp, clock.Now().Add(5*time.Minute), true)
	refused("after a login from the future", app.Confirmation{SessionToken: token})

	// A provider clock slightly ahead counts as now, not as the future.
	_, token = providerLogin(t, a, idp, clock.Now().Add(30*time.Second), false)
	if _, _, err := a.Auth.OIDCStartLink(ctx, "idp", uid, app.Confirmation{SessionToken: token}, "r"); err != nil {
		t.Errorf("auth_time 30 s ahead = %v; want it confirmed", err)
	}
	clock.Advance(app.ReauthWindow + time.Second)
	refused("the window after a skewed login", app.Confirmation{SessionToken: token})

	// A fresh login confirms; the account's only login still cannot be removed.
	_, token = providerLogin(t, a, idp, clock.Now(), true)
	if _, _, err := a.Auth.UnlinkLogin(ctx, uid, app.Confirmation{SessionToken: token}, "idp", "s1"); !errors.Is(err, app.ErrLastLogin) {
		t.Errorf("unlinking the only login = %v; want ErrLastLogin", err)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, token); !ok {
		t.Error("a refused unlink ended the session")
	}
	token, err = a.Auth.ChangePassword(ctx, uid, app.Confirmation{SessionToken: token}, "a-first-password")
	if err != nil {
		t.Fatalf("first password after a fresh login: %v", err)
	}
	// With a password, the login's age confirms nothing any more.
	if _, _, err := a.Auth.UnlinkLogin(ctx, uid, app.Confirmation{SessionToken: token}, "idp", "s1"); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("fresh session without the password = %v; want ErrInvalidCredentials", err)
	}
}

// Removing a login replaces the session; that must not start the window over.
func TestUnlinkLoginDoesNotRenewTheConfirmationWindow(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "sso@example.com", EmailVerified: true}}
	a, store, clock := newOIDCClockApp(t, idp, app.OIDCProviderConfig{AutoSignup: true})
	uid, token := providerLogin(t, a, idp, clock.Now(), true)
	for _, sub := range []string{"s2", "s3"} {
		if err := store.Users.LinkIdentity(ctx, uid, "idp", sub, ""); err != nil {
			t.Fatal(err)
		}
	}
	clock.Advance(6 * time.Minute)
	token, removed, err := a.Auth.UnlinkLogin(ctx, uid, app.Confirmation{SessionToken: token}, "idp", "s2")
	if err != nil || !removed {
		t.Fatalf("UnlinkLogin = %v, %v; want it removed", removed, err)
	}
	clock.Advance(6 * time.Minute) // 12 minutes after the login, 6 after the unlink
	if _, _, err := a.Auth.UnlinkLogin(ctx, uid, app.Confirmation{SessionToken: token}, "idp", "s3"); !errors.Is(err, app.ErrReauthRequired) {
		t.Errorf("12 minutes after the login = %v; want ErrReauthRequired", err)
	}
	if ids, _ := store.Users.Identities(ctx, uid); len(ids) != 2 {
		t.Errorf("identities = %+v; want s1 and s3", ids)
	}
}

func TestUnlinkLoginRevokesEverySessionAndKeepsOthersLogins(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@idp.example", EmailVerified: true}}
	a, store, clock := newOIDCClockApp(t, idp, app.OIDCProviderConfig{})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	other, otherToken, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	confirm := app.Confirmation{Password: "password123"}
	st := startLink(t, a, me.ID, token)
	if _, err := a.Auth.OIDCFinishLink(ctx, st, st.State, "c", "r", token); err != nil {
		t.Fatal(err)
	}
	if err := store.Users.LinkIdentity(ctx, me.ID, "retired", "old", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.Users.LinkIdentity(ctx, other.ID, "idp", "theirs", ""); err != nil {
		t.Fatal(err)
	}

	got, err := a.Auth.LinkedLogins(ctx, me.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("LinkedLogins = %+v, %v; want two", got, err)
	}
	if got[0].Provider != "idp" || got[0].ProviderName != "Example IdP" || got[0].Subject != "s1" || got[0].Email != "me@idp.example" {
		t.Errorf("first login = %+v", got[0])
	}
	// A login at a provider that is no longer configured is still shown.
	if got[1].Provider != "retired" || got[1].ProviderName != "" {
		t.Errorf("second login = %+v; want the retired provider without a name", got[1])
	}

	// Somebody who logged in through the linked login holds a session.
	_, viaProvider := providerLogin(t, a, idp, clock.Now(), false)

	if _, _, err := a.Auth.UnlinkLogin(ctx, me.ID, app.Confirmation{Password: "wrong-password"}, "idp", "s1"); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("wrong password = %v; want ErrInvalidCredentials", err)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, viaProvider); !ok {
		t.Fatal("a refused unlink ended a session")
	}

	// Naming another account's login, or none: nothing of theirs is touched
	// and the answer is the same as for a removal.
	token2, removed, err := a.Auth.UnlinkLogin(ctx, me.ID, confirm, "idp", "theirs")
	if err != nil || removed {
		t.Fatalf("unlinking a login that is not mine = %v, %v; want the idempotent answer, nothing removed", removed, err)
	}
	if u, ok, _ := store.Users.ByIdentity(ctx, "idp", "theirs"); !ok || u.ID != other.ID {
		t.Fatal("another account's identity was removed")
	}
	if uid, ok, _ := a.Auth.Authenticate(ctx, otherToken); !ok || uid != other.ID {
		t.Fatal("another account's session was revoked")
	}
	if ids, _ := store.Users.Identities(ctx, me.ID); len(ids) != 2 {
		t.Fatalf("my logins after a no-op unlink = %+v", ids)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, token); ok {
		t.Error("the no-op unlink left my old session alive (a repeated call must complete a half-done one)")
	}
	_, viaProvider = providerLogin(t, a, idp, clock.Now(), false)

	fresh, removed, err := a.Auth.UnlinkLogin(ctx, me.ID, confirm, "idp", "s1")
	if err != nil || !removed {
		t.Fatalf("UnlinkLogin = %v, %v; want it removed", removed, err)
	}
	for name, old := range map[string]string{"the provider's": viaProvider, "the caller's old": token2} {
		if _, ok, _ := a.Auth.Authenticate(ctx, old); ok {
			t.Errorf("%s session survived the unlink", name)
		}
	}
	if uid, ok, _ := a.Auth.Authenticate(ctx, fresh); !ok || uid != me.ID {
		t.Errorf("the returned session = %q, %v; want the caller's", uid, ok)
	}
	if _, ok, _ := store.Users.ByIdentity(ctx, "idp", "s1"); ok {
		t.Error("the identity is still linked")
	}
	// The provider no longer opens the account.
	st2 := start(t, a)
	if _, _, err := a.Auth.OIDCFinish(ctx, st2, st2.State, "c", "https://app.example/cb", ""); err == nil {
		t.Error("the removed login still logs in")
	}
}

// vanishingIdentity is a Users whose identity is removed right after a login
// looked it up: the race between OIDCFinish and UnlinkLogin.
type vanishingIdentity struct {
	app.Users
	lookups int
}

func (v *vanishingIdentity) ByIdentity(ctx context.Context, provider, subject string) (domain.User, bool, error) {
	v.lookups++
	u, ok, err := v.Users.ByIdentity(ctx, provider, subject)
	if ok && v.lookups == 1 {
		if _, err := v.UnlinkIdentity(ctx, u.ID, provider, subject, nil); err != nil {
			return domain.User{}, false, err
		}
	}
	return u, ok, err
}

func TestOIDCLoginThroughALoginRemovedMeanwhileLeavesNoSession(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	sessions := &recordingSessions{Sessions: store.Sessions}
	users := &vanishingIdentity{Users: store.Users}
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: true}}
	a := app.New(app.Deps{
		Users: users, Sessions: sessions, Hasher: crypto.Hasher{},
		OIDC: []app.OIDCProviderConfig{{ID: "idp", Name: "IdP", Provider: idp}},
	})
	me, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Users.LinkIdentity(ctx, me.ID, "idp", "s1", ""); err != nil {
		t.Fatal(err)
	}
	before := len(sessions.hashes)
	st := start(t, a)
	u, token, err := a.Auth.OIDCFinish(ctx, st, st.State, "c", "https://app.example/cb", "")
	if !errors.Is(err, app.ErrOIDCState) || token != "" || u.ID != "" {
		t.Fatalf("OIDCFinish = %+v, %q, %v; want ErrOIDCState and nothing else", u, token, err)
	}
	if len(sessions.hashes) != before+1 {
		t.Fatalf("sessions created = %d; the test expects the one that is then revoked", len(sessions.hashes)-before)
	}
	if _, ok, _ := store.Sessions.Lookup(ctx, sessions.hashes[len(sessions.hashes)-1], time.Now()); ok {
		t.Error("the login through a removed identity left a live session")
	}
}

// The operator's opt-in for a provider that never reports auth_time.
func TestReauthWithoutAuthTimeIsAnOptIn(t *testing.T) {
	ctx := context.Background()
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "sso@example.com", EmailVerified: true}}
	a, _, clock := newOIDCClockApp(t, idp, app.OIDCProviderConfig{AutoSignup: true, ReauthWithoutAuthTime: true})
	confirmed := func(token string) error {
		uid, _, _ := a.Auth.Authenticate(ctx, token)
		_, _, err := a.Auth.OIDCStartLink(ctx, "idp", uid, app.Confirmation{SessionToken: token}, "r")
		return err
	}
	// An ordinary login still confirms nothing.
	_, token := providerLogin(t, a, idp, time.Time{}, false)
	if err := confirmed(token); !errors.Is(err, app.ErrReauthRequired) {
		t.Errorf("ordinary login without auth_time = %v; want ErrReauthRequired", err)
	}
	// A fresh one counts from the moment it was made, for the window only.
	_, token = providerLogin(t, a, idp, time.Time{}, true)
	if err := confirmed(token); err != nil {
		t.Errorf("fresh login without auth_time, opted in = %v; want it confirmed", err)
	}
	clock.Advance(app.ReauthWindow + time.Second)
	if err := confirmed(token); !errors.Is(err, app.ErrReauthRequired) {
		t.Errorf("after the window = %v; want ErrReauthRequired", err)
	}
	// The opt-in does not make a REPORTED old auth_time count.
	_, token = providerLogin(t, a, idp, clock.Now().Add(-time.Hour), true)
	if err := confirmed(token); !errors.Is(err, app.ErrReauthRequired) {
		t.Errorf("fresh login with an old auth_time, opted in = %v; want ErrReauthRequired", err)
	}
}
