package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/webauthn"
	"github.com/johnnycube/archivist/internal/adapters/webauthn/webauthntest"
	"github.com/johnnycube/archivist/internal/app"
)

const pkOrigin = "https://archive.example.com"

// passkeyApp is an App over one memory store with passkeys on and a clock
// the test moves.
type passkeyApp struct {
	*app.App
	store *memory.Store
	now   time.Time
}

func newPasskeyApp(t *testing.T) *passkeyApp {
	t.Helper()
	v, err := webauthn.New(pkOrigin, "Archivist")
	if err != nil {
		t.Fatal(err)
	}
	f := &passkeyApp{store: memory.NewStore(memory.Options{SessionTTL: time.Hour}), now: time.Now().UTC().Truncate(time.Second)}
	f.App = app.New(app.Deps{
		Users: f.store.Users, Sessions: f.store.Sessions, Hasher: cryptoHasher{}, Audit: f.store.Audit,
		Attempts: f.store.Attempts, SecondFactors: f.store.SecondFactors, Codes: crypto.TOTP{},
		Passkeys: f.store.Passkeys, PasskeyVerifier: v,
		Clock: func() time.Time { return f.now },
	})
	return f
}

var pkCtx = context.Background()

func (f *passkeyApp) signUp(t *testing.T, email string) string {
	t.Helper()
	u, _, err := f.Auth.SignUp(pkCtx, email, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// add registers d as a passkey of userID under name.
func (f *passkeyApp) add(t *testing.T, userID string, d *webauthntest.Device, name string) app.Passkey {
	t.Helper()
	options, token, err := f.Auth.PasskeyRegisterStart(pkCtx, userID, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatalf("PasskeyRegisterStart: %v", err)
	}
	response, err := d.Create(options)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.Auth.PasskeyRegisterFinish(pkCtx, userID, token, name, response)
	if err != nil {
		t.Fatalf("PasskeyRegisterFinish: %v", err)
	}
	return p
}

// login logs in with d and returns the user id and the session token.
func (f *passkeyApp) login(t *testing.T, d *webauthntest.Device) (string, string, error) {
	t.Helper()
	options, token, err := f.Auth.PasskeyLoginStart(pkCtx)
	if err != nil {
		t.Fatalf("PasskeyLoginStart: %v", err)
	}
	response, err := d.Get(options)
	if err != nil {
		t.Fatal(err)
	}
	u, session, err := f.Auth.PasskeyLoginFinish(pkCtx, token, response, "")
	return u.ID, session, err
}

func TestAPasskeyLogsItsOwnerIn(t *testing.T) {
	f := newPasskeyApp(t)
	alice, bob := f.signUp(t, "alice@example.com"), f.signUp(t, "bob@example.com")
	phone, bobs := webauthntest.NewDevice(pkOrigin), webauthntest.NewDevice(pkOrigin)
	p := f.add(t, alice, phone, "  Phone  ")
	f.add(t, bob, bobs, "")
	if p.ID == "" || p.Name != "Phone" || !p.CreatedAt.Equal(f.now) {
		t.Errorf("added passkey = %+v", p)
	}

	f.now = f.now.Add(time.Minute)
	got, session, err := f.login(t, phone)
	if err != nil || got != alice || session == "" {
		t.Fatalf("login = %q, %q, %v; want alice", got, session, err)
	}
	if uid, ok, _ := f.Auth.Authenticate(pkCtx, session); !ok || uid != alice {
		t.Errorf("the session is %q, %v; want alice's", uid, ok)
	}
	if got, _, err := f.login(t, bobs); err != nil || got != bob {
		t.Errorf("bob's login = %q, %v", got, err)
	}
	list, err := f.Auth.ListPasskeys(pkCtx, alice)
	if err != nil || len(list) != 1 || !list[0].LastUsedAt.Equal(f.now) || list[0].Name != "Phone" {
		t.Errorf("alice's passkeys = %+v, %v", list, err)
	}
	if list, _ := f.Auth.ListPasskeys(pkCtx, bob); len(list) != 1 || list[0].Name != "Passkey" {
		t.Errorf("bob's passkeys = %+v; want one named Passkey", list)
	}
	if got := auditActions(t, f.App, alice); !slices.Contains(got, app.AuditPasskeyAdded) || !slices.Contains(got, app.AuditLoggedInPasskey) {
		t.Errorf("alice's activity = %v", got)
	}
	// A login with a passkey is a recent login: it confirms like one.
	if err := f.Auth.RemovePasskey(pkCtx, alice, p.ID, app.Confirmation{Password: tfPassword}); err != nil {
		t.Errorf("RemovePasskey: %v", err)
	}
}

func TestAPasskeyLoginAsksForNoSecondFactor(t *testing.T) {
	f := newPasskeyApp(t)
	alice := f.signUp(t, "alice@example.com")
	e, err := f.Auth.TwoFactorSetup(pkCtx, alice, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatal(err)
	}
	code, _ := crypto.TOTP{}.Code(e.Secret, f.now.Unix()/30)
	if _, err := f.Auth.TwoFactorEnable(pkCtx, alice, code); err != nil {
		t.Fatal(err)
	}
	d := webauthntest.NewDevice(pkOrigin)
	f.add(t, alice, d, "key")
	if got, _, err := f.login(t, d); err != nil || got != alice {
		t.Errorf("passkey login with two-factor on = %q, %v", got, err)
	}
	if _, _, err := f.Auth.LogInGuarded(pkCtx, "alice@example.com", tfPassword, "", ""); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Errorf("password login = %v; want ErrSecondFactorRequired still", err)
	}
}

func TestAddingAPasskeyIsConfirmed(t *testing.T) {
	f := newPasskeyApp(t)
	alice := f.signUp(t, "alice@example.com")
	if _, _, err := f.Auth.PasskeyRegisterStart(pkCtx, alice, app.Confirmation{Password: "wrong-password"}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("start with a wrong password = %v; want ErrInvalidCredentials", err)
	}
	if _, _, err := f.Auth.PasskeyRegisterStart(pkCtx, alice, app.Confirmation{}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("start without a password = %v; want ErrInvalidCredentials", err)
	}
	if _, _, err := f.Auth.PasskeyRegisterStart(pkCtx, "00000000-0000-4000-8000-000000000000", app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("start for nobody = %v; want ErrNotFound", err)
	}
	p := f.add(t, alice, webauthntest.NewDevice(pkOrigin), "key")
	for _, c := range []app.Confirmation{{}, {Password: "wrong-password"}} {
		if err := f.Auth.RemovePasskey(pkCtx, alice, p.ID, c); !errors.Is(err, app.ErrInvalidCredentials) {
			t.Errorf("remove with %+v = %v; want ErrInvalidCredentials", c, err)
		}
	}
	if list, _ := f.Auth.ListPasskeys(pkCtx, alice); len(list) != 1 {
		t.Error("an unconfirmed removal removed the passkey")
	}
	if got := auditActions(t, f.App, alice); slices.Contains(got, app.AuditPasskeyRemoved) {
		t.Errorf("activity records a removal that did not happen: %v", got)
	}
}

func TestAChallengeIsAnsweredOnceInTimeAndForItsPurpose(t *testing.T) {
	f := newPasskeyApp(t)
	alice, bob := f.signUp(t, "alice@example.com"), f.signUp(t, "bob@example.com")
	d := webauthntest.NewDevice(pkOrigin)
	f.add(t, alice, d, "key")

	// Once.
	options, token, _ := f.Auth.PasskeyLoginStart(pkCtx)
	response, _ := d.Get(options)
	if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, token, response, ""); err != nil {
		t.Fatalf("first answer: %v", err)
	}
	if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, token, response, ""); !errors.Is(err, app.ErrCeremonyExpired) {
		t.Errorf("the same answer again = %v; want ErrCeremonyExpired", err)
	}
	// A captured answer does not answer a fresh challenge either.
	_, token2, _ := f.Auth.PasskeyLoginStart(pkCtx)
	if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, token2, response, ""); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("an old answer to a new challenge = %v; want ErrInvalidCredentials", err)
	}
	// In time.
	options, token, _ = f.Auth.PasskeyLoginStart(pkCtx)
	response, _ = d.Get(options)
	f.now = f.now.Add(app.PasskeyCeremonyWindow + time.Second)
	if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, token, response, ""); !errors.Is(err, app.ErrCeremonyExpired) {
		t.Errorf("a late answer = %v; want ErrCeremonyExpired", err)
	}
	// For its purpose: a registration's challenge is no login's, nor the reverse.
	regOptions, regToken, err := f.Auth.PasskeyRegisterStart(pkCtx, alice, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, regToken, response, ""); !errors.Is(err, app.ErrCeremonyExpired) {
		t.Errorf("a login answered with a registration's token = %v; want ErrCeremonyExpired", err)
	}
	_, loginToken, _ := f.Auth.PasskeyLoginStart(pkCtx)
	second := webauthntest.NewDevice(pkOrigin)
	created, _ := second.Create(regOptions)
	if _, err := f.Auth.PasskeyRegisterFinish(pkCtx, alice, loginToken, "x", created); !errors.Is(err, app.ErrCeremonyExpired) {
		t.Errorf("a registration answered with a login's token = %v; want ErrCeremonyExpired", err)
	}
	// And for its user: bob cannot finish what alice confirmed.
	regOptions, regToken, _ = f.Auth.PasskeyRegisterStart(pkCtx, alice, app.Confirmation{Password: tfPassword})
	created, _ = second.Create(regOptions)
	if _, err := f.Auth.PasskeyRegisterFinish(pkCtx, bob, regToken, "x", created); !errors.Is(err, app.ErrCeremonyExpired) {
		t.Errorf("bob finishing alice's registration = %v; want ErrCeremonyExpired", err)
	}
	for _, token := range []string{"", "no-such-token"} {
		if _, _, err := f.Auth.PasskeyLoginFinish(pkCtx, token, response, ""); !errors.Is(err, app.ErrCeremonyExpired) {
			t.Errorf("token %q = %v; want ErrCeremonyExpired", token, err)
		}
	}
	if list, _ := f.Auth.ListPasskeys(pkCtx, bob); len(list) != 0 {
		t.Errorf("bob got %d passkeys", len(list))
	}
	if list, _ := f.Auth.ListPasskeys(pkCtx, alice); len(list) != 1 {
		t.Errorf("alice holds %d passkeys; want 1", len(list))
	}
}

func TestWhatIsNotAKnownPasskeyLogsNobodyIn(t *testing.T) {
	f := newPasskeyApp(t)
	alice := f.signUp(t, "alice@example.com")
	d := webauthntest.NewDevice(pkOrigin)
	p := f.add(t, alice, d, "key")
	denied := func(what string, dev *webauthntest.Device) {
		t.Helper()
		if uid, session, err := f.login(t, dev); !errors.Is(err, app.ErrInvalidCredentials) || uid != "" || session != "" {
			t.Errorf("%s: login = %q, %q, %v; want ErrInvalidCredentials", what, uid, session, err)
		}
	}
	denied("a passkey nobody registered", webauthntest.NewDevice(pkOrigin))
	phish := d.Clone()
	phish.Origin = "https://archive.example.com.evil.example"
	denied("an answer made on another site", phish)
	lax := d.Clone()
	lax.Unverified = true
	denied("an authenticator that did not verify its user", lax)

	// A counter that went backwards: two copies are in use.
	d.Counter = 10
	if _, _, err := f.login(t, d); err != nil {
		t.Fatalf("login at counter 10: %v", err)
	}
	copied := d.Clone()
	copied.Counter = 4
	denied("a copy with an older counter", copied)
	if got := auditActions(t, f.App, alice); !slices.Contains(got, app.AuditPasskeyCloned) {
		t.Errorf("the owner is not told about the refused copy: %v", got)
	}

	// Removed: gone at once, and the same for a deleted account.
	if err := f.Auth.RemovePasskey(pkCtx, alice, p.ID, app.Confirmation{Password: tfPassword}); err != nil {
		t.Fatal(err)
	}
	denied("a removed passkey", d)
	if err := f.Auth.RemovePasskey(pkCtx, alice, p.ID, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("removing it again = %v; want ErrNotFound", err)
	}
	other := webauthntest.NewDevice(pkOrigin)
	f.add(t, alice, other, "key")
	if err := f.Auth.DeleteAccount(pkCtx, alice, app.Confirmation{Password: tfPassword}); err != nil {
		t.Fatal(err)
	}
	denied("the passkey of a deleted account", other)
	if got := auditActions(t, f.App, alice); len(got) != 0 {
		t.Errorf("a deleted account has activity: %v", got)
	}
}

func TestPasskeysAreScopedAndBounded(t *testing.T) {
	f := newPasskeyApp(t)
	alice, bob := f.signUp(t, "alice@example.com"), f.signUp(t, "bob@example.com")
	d := webauthntest.NewDevice(pkOrigin)
	p := f.add(t, alice, d, "key")
	if err := f.Auth.RemovePasskey(pkCtx, bob, p.ID, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("bob removing alice's passkey = %v; want ErrNotFound", err)
	}
	// The same authenticator again: for its owner and for somebody else.
	for _, user := range []string{alice, bob} {
		options, token, err := f.Auth.PasskeyRegisterStart(pkCtx, user, app.Confirmation{Password: tfPassword})
		if err != nil {
			t.Fatal(err)
		}
		response, _ := d.Create(options)
		if _, err := f.Auth.PasskeyRegisterFinish(pkCtx, user, token, "again", response); !errors.Is(err, app.ErrPasskeyExists) {
			t.Errorf("registering a known credential = %v; want ErrPasskeyExists", err)
		}
	}
	for _, name := range []string{strings.Repeat("x", 101), "a\x00b", "line\nbreak", "\xff\xfe"} {
		options, token, _ := f.Auth.PasskeyRegisterStart(pkCtx, bob, app.Confirmation{Password: tfPassword})
		response, _ := webauthntest.NewDevice(pkOrigin).Create(options)
		if _, err := f.Auth.PasskeyRegisterFinish(pkCtx, bob, token, name, response); !errors.Is(err, app.ErrBadPasskeyName) {
			t.Errorf("name %q = %v; want ErrBadPasskeyName", name, err)
		}
	}
	for i := 1; i < app.MaxPasskeys; i++ {
		f.add(t, alice, webauthntest.NewDevice(pkOrigin), "key")
	}
	if _, _, err := f.Auth.PasskeyRegisterStart(pkCtx, alice, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrTooManyPasskeys) {
		t.Errorf("start at the limit = %v; want ErrTooManyPasskeys", err)
	}
	if list, _ := f.Auth.ListPasskeys(pkCtx, bob); len(list) != 0 {
		t.Errorf("bob holds %d passkeys; want none", len(list))
	}
}

func TestTheOperatorRemovesPasskeys(t *testing.T) {
	f := newPasskeyApp(t)
	alice, bob := f.signUp(t, "alice@example.com"), f.signUp(t, "bob@example.com")
	d, bobs := webauthntest.NewDevice(pkOrigin), webauthntest.NewDevice(pkOrigin)
	f.add(t, alice, d, "one")
	f.add(t, alice, webauthntest.NewDevice(pkOrigin), "two")
	f.add(t, bob, bobs, "bob's")
	_, session, err := f.login(t, d)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.Admin.RemovePasskeys(pkCtx, "alice@example.com"); err != nil || n != 2 {
		t.Fatalf("RemovePasskeys = %d, %v; want 2", n, err)
	}
	if _, ok, _ := f.Auth.Authenticate(pkCtx, session); ok {
		t.Error("the session of the removed passkey is still alive")
	}
	if _, _, err := f.login(t, d); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("login with a removed passkey = %v", err)
	}
	if got, _, err := f.login(t, bobs); err != nil || got != bob {
		t.Errorf("bob's login = %q, %v", got, err)
	}
	if got := auditActions(t, f.App, alice); !slices.Contains(got, app.AuditPasskeysRemovedByAdm) {
		t.Errorf("alice's activity = %v", got)
	}
	if n, err := f.Admin.RemovePasskeys(pkCtx, "alice@example.com"); err != nil || n != 0 {
		t.Errorf("a second RemovePasskeys = %d, %v", n, err)
	}
	if _, err := f.Admin.RemovePasskeys(pkCtx, "nobody@example.com"); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("RemovePasskeys for nobody = %v; want ErrNotFound", err)
	}
}

func TestWithoutAVerifierThereAreNoPasskeys(t *testing.T) {
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	for name, deps := range map[string]app.Deps{
		"neither":       {},
		"only a store":  {Passkeys: store.Passkeys},
		"only verifier": {PasskeyVerifier: func() app.PasskeyVerifier { v, _ := webauthn.New(pkOrigin, "x"); return v }()},
	} {
		deps.Users, deps.Sessions, deps.Hasher = store.Users, store.Sessions, cryptoHasher{}
		a := app.New(deps)
		if a.Auth.PasskeysEnabled() {
			t.Errorf("%s: passkeys are on", name)
		}
		if _, _, err := a.Auth.PasskeyLoginStart(pkCtx); !errors.Is(err, app.ErrPasskeysUnavailable) {
			t.Errorf("%s: PasskeyLoginStart = %v", name, err)
		}
		if _, _, err := a.Auth.PasskeyLoginFinish(pkCtx, "t", []byte("{}"), ""); !errors.Is(err, app.ErrPasskeysUnavailable) {
			t.Errorf("%s: PasskeyLoginFinish = %v", name, err)
		}
		if _, _, err := a.Auth.PasskeyRegisterStart(pkCtx, "u", app.Confirmation{}); !errors.Is(err, app.ErrPasskeysUnavailable) {
			t.Errorf("%s: PasskeyRegisterStart = %v", name, err)
		}
		if _, err := a.Auth.PasskeyRegisterFinish(pkCtx, "u", "t", "n", nil); !errors.Is(err, app.ErrPasskeysUnavailable) {
			t.Errorf("%s: PasskeyRegisterFinish = %v", name, err)
		}
		if err := a.Auth.RemovePasskey(pkCtx, "u", "id", app.Confirmation{}); !errors.Is(err, app.ErrPasskeysUnavailable) {
			t.Errorf("%s: RemovePasskey = %v", name, err)
		}
		if list, err := a.Auth.ListPasskeys(pkCtx, "u"); err != nil || len(list) != 0 {
			t.Errorf("%s: ListPasskeys = %v, %v", name, list, err)
		}
	}
}

// vanishingPasskeys removes a passkey right after its use was recorded: what
// the operator's remove-passkeys does when it lands in the middle of a login.
type vanishingPasskeys struct {
	app.Passkeys
	armed bool
}

func (v *vanishingPasskeys) Used(ctx context.Context, userID, id string, record []byte, at time.Time) (bool, error) {
	ok, err := v.Passkeys.Used(ctx, userID, id, record, at)
	if v.armed && ok && err == nil {
		_, err = v.RemoveAll(ctx, userID)
	}
	return ok, err
}

func TestAPasskeyRemovedDuringItsLoginLogsNobodyIn(t *testing.T) {
	verifier, err := webauthn.New(pkOrigin, "Archivist")
	if err != nil {
		t.Fatal(err)
	}
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	keys := &vanishingPasskeys{Passkeys: store.Passkeys}
	f := &passkeyApp{store: store, now: time.Now().UTC().Truncate(time.Second)}
	f.App = app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}, Audit: store.Audit,
		Passkeys: keys, PasskeyVerifier: verifier, Clock: func() time.Time { return f.now },
	})
	alice := f.signUp(t, "alice@example.com")
	d := webauthntest.NewDevice(pkOrigin)
	f.add(t, alice, d, "key")
	before, err := f.Auth.ListSessions(pkCtx, alice, "")
	if err != nil {
		t.Fatal(err)
	}

	keys.armed = true
	if uid, session, err := f.login(t, d); !errors.Is(err, app.ErrInvalidCredentials) || uid != "" || session != "" {
		t.Fatalf("login = %q, %q, %v; want ErrInvalidCredentials", uid, session, err)
	}
	after, err := f.Auth.ListSessions(pkCtx, alice, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("the login left a session behind: %d sessions, %d before", len(after), len(before))
	}
	if got := auditActions(t, f.App, alice); slices.Contains(got, app.AuditLoggedInPasskey) {
		t.Errorf("activity records a login that did not happen: %v", got)
	}
}
