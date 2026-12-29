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
	"github.com/johnnycube/archivist/internal/app"
)

// twoFactorApp is an App over one memory store with a clock the test moves.
type twoFactorApp struct {
	*app.App
	store *memory.Store
	now   time.Time
}

func newTwoFactorApp(t *testing.T) *twoFactorApp {
	t.Helper()
	f := &twoFactorApp{store: memory.NewStore(memory.Options{SessionTTL: time.Hour}), now: time.Date(2026, 3, 1, 12, 0, 10, 0, time.UTC)}
	f.App = app.New(app.Deps{
		Users: f.store.Users, Sessions: f.store.Sessions, Hasher: cryptoHasher{}, Audit: f.store.Audit,
		Attempts: f.store.Attempts, SecondFactors: f.store.SecondFactors, Codes: crypto.TOTP{},
		Clock: func() time.Time { return f.now },
	})
	return f
}

// code is what the authenticator shows offset steps from now.
func (f *twoFactorApp) code(t *testing.T, secret string, offset int64) string {
	t.Helper()
	c, err := crypto.TOTP{}.Code(secret, f.now.Unix()/30+offset)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// wrong is a code the authenticator does not show within the accepted window.
func (f *twoFactorApp) wrong(t *testing.T, secret string) string {
	t.Helper()
	near := []string{f.code(t, secret, -1), f.code(t, secret, 0), f.code(t, secret, 1)}
	for _, c := range []string{"000000", "111111", "222222", "333333"} {
		if !slices.Contains(near, c) {
			return c
		}
	}
	t.Fatal("no wrong code found")
	return ""
}

const (
	tfEmail    = "me@example.com"
	tfPassword = "password123"
)

// enrol signs the user up and switches the second factor on; it returns the
// user id, the secret and the recovery codes.
func (f *twoFactorApp) enrol(t *testing.T) (userID, secret string, recovery []string) {
	t.Helper()
	ctx := context.Background()
	u, _, err := f.Auth.SignUp(ctx, tfEmail, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	e, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatalf("TwoFactorSetup = %v", err)
	}
	recovery, err = f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, e.Secret, 0))
	if err != nil {
		t.Fatalf("TwoFactorEnable = %v", err)
	}
	f.now = f.now.Add(app.TOTPStep) // the code that enabled it is used up
	return u.ID, e.Secret, recovery
}

func (f *twoFactorApp) login(code string) error {
	_, token, err := f.Auth.LogInWithCode(context.Background(), tfEmail, tfPassword, code, "", "client")
	if err == nil && token == "" {
		return errors.New("a login without a token")
	}
	return err
}

func TestTwoFactorSetupAsksForThePasswordAndACode(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	u, _, err := f.Auth.SignUp(ctx, tfEmail, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := f.Auth.TwoFactor(ctx, u.ID); err != nil || !st.Available || !st.HasPassword || st.Enabled {
		t.Fatalf("status of a new account = %+v, %v", st, err)
	}
	if _, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: "not-the-password"}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Fatalf("setup with a wrong password = %v; want ErrInvalidCredentials", err)
	}
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, "123456"); !errors.Is(err, app.ErrSecondFactorOff) {
		t.Fatalf("enable without a setup = %v; want ErrSecondFactorOff", err)
	}
	first, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"otpauth://totp/Archivist:me@example.com?", "secret=" + first.Secret, "issuer=Archivist", "digits=6", "period=30", "algorithm=SHA1"} {
		if !strings.Contains(first.URI, want) {
			t.Errorf("URI %q lacks %q", first.URI, want)
		}
	}
	// A setup in progress changes nothing about the login.
	if err := f.login(""); err != nil {
		t.Fatalf("login during a setup = %v", err)
	}
	if st, _ := f.Auth.TwoFactor(ctx, u.ID); st.Enabled {
		t.Fatal("a pending setup counts as enabled")
	}
	// Starting again replaces the secret: a code of the first no longer enables.
	second, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword})
	if err != nil || second.Secret == first.Secret {
		t.Fatalf("second setup = %+v, %v", second, err)
	}
	for _, bad := range []string{f.code(t, first.Secret, 0), f.wrong(t, second.Secret), "", "abcdef", f.code(t, second.Secret, 2)} {
		if bad == f.code(t, second.Secret, 0) {
			continue // one in a million: the two secrets agree right now
		}
		if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, bad); !errors.Is(err, app.ErrInvalidSecondFactor) {
			t.Fatalf("enable with %q = %v; want ErrInvalidSecondFactor", bad, err)
		}
	}
	codes, err := f.Auth.TwoFactorEnable(ctx, u.ID, " "+f.code(t, second.Secret, 0)[:3]+" "+f.code(t, second.Secret, 0)[3:])
	if err != nil || len(codes) != app.RecoveryCodeCount {
		t.Fatalf("enable = %d codes, %v", len(codes), err)
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Errorf("recovery code %q is not of the form xxxxx-xxxxx, or twice in the list", c)
		}
		seen[c] = true
	}
	if st, err := f.Auth.TwoFactor(ctx, u.ID); err != nil || !st.Enabled || st.RecoveryCodes != app.RecoveryCodeCount || !st.EnabledAt.Equal(f.now) {
		t.Fatalf("status after enabling = %+v, %v", st, err)
	}
	// It is on: neither a second setup nor a second enable.
	if _, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrSecondFactorEnabled) {
		t.Errorf("setup while enabled = %v; want ErrSecondFactorEnabled", err)
	}
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, second.Secret, 0)); !errors.Is(err, app.ErrSecondFactorEnabled) {
		t.Errorf("enable while enabled = %v; want ErrSecondFactorEnabled", err)
	}
	if got := auditActions(t, f.App, u.ID); !slices.Contains(got, app.AuditTwoFactorEnabled) {
		t.Errorf("activity = %v; want %s in it", got, app.AuditTwoFactorEnabled)
	}
}

func auditActions(t *testing.T, a *app.App, userID string) []string {
	t.Helper()
	entries, err := a.Auth.Activity(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Action)
	}
	return out
}

func TestLoginWithASecondFactor(t *testing.T) {
	f := newTwoFactorApp(t)
	_, secret, _ := f.enrol(t)

	if err := f.login(""); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Fatalf("login without a code = %v; want ErrSecondFactorRequired", err)
	}
	if err := f.login("   "); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Fatalf("login with a blank code = %v; want ErrSecondFactorRequired", err)
	}
	// A wrong password says nothing about the second factor, code or not.
	for _, code := range []string{"", f.code(t, secret, 0)} {
		if _, _, err := f.Auth.LogInWithCode(context.Background(), tfEmail, "not-the-password", code, "", "client"); !errors.Is(err, app.ErrInvalidCredentials) {
			t.Fatalf("wrong password with code %q = %v; want ErrInvalidCredentials", code, err)
		}
	}
	if err := f.login(f.wrong(t, secret)); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("login with a wrong code = %v; want ErrInvalidSecondFactor", err)
	}
	// The code that switched it on (one step ago) was used for that.
	if err := f.login(f.code(t, secret, -1)); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("login with the code of the setup = %v; want ErrInvalidSecondFactor", err)
	}
	if err := f.login(f.code(t, secret, 0)); err != nil {
		t.Fatalf("login with the current code = %v", err)
	}
	// A code works once.
	if err := f.login(f.code(t, secret, 0)); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("the same code again = %v; want ErrInvalidSecondFactor", err)
	}
	// A phone whose clock is a step ahead: accepted, and then nothing older.
	if err := f.login(f.code(t, secret, 1)); err != nil {
		t.Fatalf("login with the next step's code = %v", err)
	}
	f.now = f.now.Add(app.TOTPStep)
	if err := f.login(f.code(t, secret, 0)); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("a code of a step already used = %v; want ErrInvalidSecondFactor", err)
	}
	// ... and a step behind, two steps on.
	f.now = f.now.Add(2 * app.TOTPStep)
	if err := f.login(f.code(t, secret, -1)); err != nil {
		t.Fatalf("login with the previous step's code = %v", err)
	}
	// Two steps off is too far.
	f.now = f.now.Add(10 * app.TOTPStep)
	for _, off := range []int64{-2, 2} {
		c := f.code(t, secret, off)
		if slices.Contains([]string{f.code(t, secret, -1), f.code(t, secret, 0), f.code(t, secret, 1)}, c) {
			continue
		}
		if err := f.login(c); !errors.Is(err, app.ErrInvalidSecondFactor) {
			t.Fatalf("a code %d steps off = %v; want ErrInvalidSecondFactor", off, err)
		}
	}
	// The login without a code is still the one for accounts without one.
	if _, _, err := f.Auth.LogInGuarded(context.Background(), tfEmail, tfPassword, "", "client"); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Errorf("LogInGuarded = %v; want ErrSecondFactorRequired", err)
	}
}

func TestRecoveryCodesWorkOnce(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	uid, _, recovery := f.enrol(t)

	if err := f.login("aaaaa-aaaaa"); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("an unknown recovery code = %v; want ErrInvalidSecondFactor", err)
	}
	// As people type them: upper case, spaces, no dash.
	typed := " " + strings.ToUpper(strings.ReplaceAll(recovery[0], "-", " ")) + " "
	if err := f.login(typed); err != nil {
		t.Fatalf("login with a recovery code typed as %q = %v", typed, err)
	}
	if err := f.login(recovery[0]); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("a used recovery code = %v; want ErrInvalidSecondFactor", err)
	}
	if st, _ := f.Auth.TwoFactor(ctx, uid); st.RecoveryCodes != app.RecoveryCodeCount-1 {
		t.Errorf("unused codes = %d; want %d", st.RecoveryCodes, app.RecoveryCodeCount-1)
	}
	if got := auditActions(t, f.App, uid); len(got) < 2 || got[0] != app.AuditLoggedIn || got[1] != app.AuditRecoveryCodeUsed {
		t.Errorf("activity = %v; want the login and the recovery code first", got)
	}

	if _, err := f.Auth.TwoFactorRecoveryCodes(ctx, uid, app.Confirmation{Password: "not-the-password"}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Fatalf("new codes with a wrong password = %v", err)
	}
	fresh, err := f.Auth.TwoFactorRecoveryCodes(ctx, uid, app.Confirmation{Password: tfPassword})
	if err != nil || len(fresh) != app.RecoveryCodeCount {
		t.Fatalf("new codes = %d, %v", len(fresh), err)
	}
	if err := f.login(recovery[1]); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("a replaced recovery code = %v; want ErrInvalidSecondFactor", err)
	}
	if err := f.login(fresh[3]); err != nil {
		t.Fatalf("login with a new recovery code = %v", err)
	}
}

func TestWrongCodesAreBoundedPerAccount(t *testing.T) {
	f := newTwoFactorApp(t)
	_, secret, recovery := f.enrol(t)
	ctx := context.Background()
	// From ten different clients: the budget is the account's.
	for i := range app.MaxSecondFactorFailures {
		_, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.wrong(t, secret), "", "client-"+string(rune('a'+i)))
		if !errors.Is(err, app.ErrInvalidSecondFactor) {
			t.Fatalf("wrong code %d = %v; want ErrInvalidSecondFactor", i, err)
		}
	}
	var throttled *app.TooManyAttemptsError
	for _, code := range []string{f.code(t, secret, 0), recovery[0], f.wrong(t, secret)} {
		_, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, code, "", "elsewhere")
		if !errors.As(err, &throttled) || throttled.RetryAfter <= 0 {
			t.Fatalf("code %q after the budget = %v; want a TooManyAttemptsError", code, err)
		}
	}
	// Only who knows the password learns that: anybody else gets the usual answer.
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, "not-the-password", "", "", "elsewhere"); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Fatalf("wrong password during the lockout = %v; want ErrInvalidCredentials", err)
	}
	// Asking which factor is wanted is not an attempt.
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, "", "", "elsewhere"); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Fatalf("no code during the lockout = %v; want ErrSecondFactorRequired", err)
	}
	f.now = f.now.Add(app.LoginAttemptWindow + time.Second)
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.code(t, secret, 0), "", "elsewhere"); err != nil {
		t.Fatalf("login after the window = %v", err)
	}
	// A good code does not buy new guesses: the budget only ages out.
	f.now = f.now.Add(app.TOTPStep)
	for i := range app.MaxSecondFactorFailures - 1 {
		if err := f.login(f.wrong(t, secret)); !errors.Is(err, app.ErrInvalidSecondFactor) {
			t.Fatalf("wrong code %d = %v", i, err)
		}
	}
	f.now = f.now.Add(app.TOTPStep)
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.code(t, secret, 0), "", "other-client"); err != nil {
		t.Fatalf("login = %v", err)
	}
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.wrong(t, secret), "", "other-client"); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("tenth wrong code = %v", err)
	}
	if _, _, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.wrong(t, secret), "", "other-client"); !errors.As(err, &throttled) {
		t.Fatalf("eleventh wrong code = %v; want a TooManyAttemptsError", err)
	}
}

// A stolen session cannot guess its way to completing a setup its owner left.
func TestEnablingIsBoundedToo(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	u, _, err := f.Auth.SignUp(ctx, tfEmail, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	e, err := f.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatal(err)
	}
	for i := range app.MaxSecondFactorFailures {
		if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.wrong(t, e.Secret)); !errors.Is(err, app.ErrInvalidSecondFactor) {
			t.Fatalf("wrong code %d = %v", i, err)
		}
	}
	var throttled *app.TooManyAttemptsError
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, e.Secret, 0)); !errors.As(err, &throttled) {
		t.Fatalf("enable after the budget = %v; want a TooManyAttemptsError", err)
	}
	if st, _ := f.Auth.TwoFactor(ctx, u.ID); st.Enabled {
		t.Fatal("enabled although throttled")
	}
}

func TestSwitchingTheSecondFactorOff(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	uid, secret, recovery := f.enrol(t)
	_, session, err := f.Auth.LogInWithCode(ctx, tfEmail, tfPassword, f.code(t, secret, 0), "", "client")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Auth.TwoFactorDisable(ctx, uid, app.Confirmation{Password: "not-the-password"}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Fatalf("disable with a wrong password = %v", err)
	}
	if err := f.Auth.TwoFactorDisable(ctx, uid, app.Confirmation{Password: tfPassword}); err != nil {
		t.Fatalf("disable = %v", err)
	}
	if st, _ := f.Auth.TwoFactor(ctx, uid); st.Enabled || st.RecoveryCodes != 0 {
		t.Fatalf("status after disabling = %+v", st)
	}
	if err := f.login(""); err != nil {
		t.Fatalf("login without a code after disabling = %v", err)
	}
	// The session of before is still good: nothing it rests on changed.
	if got, ok, err := f.Auth.Authenticate(ctx, session); err != nil || !ok || got != uid {
		t.Errorf("the earlier session = %q, %v, %v", got, ok, err)
	}
	if _, err := f.Auth.TwoFactorRecoveryCodes(ctx, uid, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrSecondFactorOff) {
		t.Errorf("new recovery codes while off = %v; want ErrSecondFactorOff", err)
	}
	// Switching it on again starts from nothing: no old recovery code.
	e, err := f.Auth.TwoFactorSetup(ctx, uid, app.Confirmation{Password: tfPassword})
	if err != nil || e.Secret == secret {
		t.Fatalf("setup after disabling = %+v, %v", e, err)
	}
	if _, err := f.Auth.TwoFactorEnable(ctx, uid, f.code(t, e.Secret, 0)); err != nil {
		t.Fatal(err)
	}
	if err := f.login(recovery[0]); !errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Errorf("a recovery code of the earlier setup = %v; want ErrInvalidSecondFactor", err)
	}
	got := auditActions(t, f.App, uid)
	if !slices.Contains(got, app.AuditTwoFactorDisabled) {
		t.Errorf("activity = %v; want %s in it", got, app.AuditTwoFactorDisabled)
	}
	// Disabling what is off is no event.
	if err := f.Auth.TwoFactorDisable(ctx, uid, app.Confirmation{Password: tfPassword}); err != nil {
		t.Fatal(err)
	}
	if err := f.Auth.TwoFactorDisable(ctx, uid, app.Confirmation{Password: tfPassword}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range auditActions(t, f.App, uid) {
		if a == app.AuditTwoFactorDisabled {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d %s entries; want 2", n, app.AuditTwoFactorDisabled)
	}
}

func TestTheOperatorSwitchesTheSecondFactorOff(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	uid, _, _ := f.enrol(t)
	if _, err := f.Admin.DisableTwoFactor(ctx, "nobody@example.com"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("for an unknown account = %v; want ErrNotFound", err)
	}
	was, err := f.Admin.DisableTwoFactor(ctx, tfEmail)
	if err != nil || !was {
		t.Fatalf("DisableTwoFactor = %v, %v", was, err)
	}
	if err := f.login(""); err != nil {
		t.Fatalf("login after the operator's reset = %v", err)
	}
	if was, err := f.Admin.DisableTwoFactor(ctx, tfEmail); err != nil || was {
		t.Errorf("a second DisableTwoFactor = %v, %v; want false", was, err)
	}
	if got := auditActions(t, f.App, uid); got[1] != app.AuditTwoFactorReset {
		t.Errorf("activity = %v; want %s before the login", got, app.AuditTwoFactorReset)
	}
}

func TestNoSecondFactorWithoutAPasswordOrWithoutThePorts(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	// An account that logs in through a provider only has no password to guard.
	sso, err := f.store.Users.Create(ctx, "sso@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Auth.TwoFactorSetup(ctx, sso.ID, app.Confirmation{}); !errors.Is(err, app.ErrNoPassword) {
		t.Errorf("setup without a password = %v; want ErrNoPassword", err)
	}
	if st, err := f.Auth.TwoFactor(ctx, sso.ID); err != nil || !st.Available || st.HasPassword {
		t.Errorf("status = %+v, %v", st, err)
	}
	if _, err := f.Auth.TwoFactorSetup(ctx, "no-such-user", app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("setup for nobody = %v", err)
	}

	bare := app.New(app.Deps{Users: f.store.Users, Sessions: f.store.Sessions, Hasher: cryptoHasher{}})
	u, _, err := bare.Auth.SignUp(ctx, tfEmail, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := bare.Auth.TwoFactor(ctx, u.ID); err != nil || st.Available {
		t.Errorf("status without the ports = %+v, %v", st, err)
	}
	if _, err := bare.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: tfPassword}); !errors.Is(err, app.ErrSecondFactorUnavailable) {
		t.Errorf("setup without the ports = %v", err)
	}
	if _, err := bare.Auth.TwoFactorEnable(ctx, u.ID, "123456"); !errors.Is(err, app.ErrSecondFactorUnavailable) {
		t.Errorf("enable without the ports = %v", err)
	}
	if _, err := bare.Admin.DisableTwoFactor(ctx, tfEmail); !errors.Is(err, app.ErrSecondFactorUnavailable) {
		t.Errorf("operator reset without the ports = %v", err)
	}
	if _, _, err := bare.Auth.LogInWithCode(ctx, tfEmail, tfPassword, "whatever", "", ""); err != nil {
		t.Errorf("login without the ports = %v", err)
	}
}

// A setup nobody completed does not stay open for guessing.
func TestAnUnfinishedSetupExpiresAndCanBeCancelled(t *testing.T) {
	f := newTwoFactorApp(t)
	ctx := context.Background()
	u, _, err := f.Auth.SignUp(ctx, tfEmail, tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	confirm := app.Confirmation{Password: tfPassword}
	e, err := f.Auth.TwoFactorSetup(ctx, u.ID, confirm)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(app.TwoFactorSetupWindow + time.Second)
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, e.Secret, 0)); !errors.Is(err, app.ErrSecondFactorOff) {
		t.Fatalf("enable after the window = %v; want ErrSecondFactorOff", err)
	}
	if _, ok, _ := f.store.SecondFactors.Get(ctx, u.ID); ok {
		t.Error("the expired setup is still stored")
	}

	// Cancelling drops a setup in progress ...
	e, err = f.Auth.TwoFactorSetup(ctx, u.ID, confirm)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Auth.TwoFactorCancel(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, e.Secret, 0)); !errors.Is(err, app.ErrSecondFactorOff) {
		t.Fatalf("enable after cancelling = %v; want ErrSecondFactorOff", err)
	}
	// ... and never a factor that is on.
	e, err = f.Auth.TwoFactorSetup(ctx, u.ID, confirm)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(app.TwoFactorSetupWindow - time.Second) // just in time
	if _, err := f.Auth.TwoFactorEnable(ctx, u.ID, f.code(t, e.Secret, 0)); err != nil {
		t.Fatalf("enable within the window = %v", err)
	}
	if err := f.Auth.TwoFactorCancel(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.Auth.TwoFactor(ctx, u.ID); !st.Enabled {
		t.Fatal("cancelling switched an enabled second factor off")
	}
}

// Wired with the store but without the arithmetic, an account that has a
// second factor is closed, not open.
func TestHalfWiredSecondFactorFailsClosed(t *testing.T) {
	f := newTwoFactorApp(t)
	f.enrol(t)
	half := app.New(app.Deps{
		Users: f.store.Users, Sessions: f.store.Sessions, Hasher: cryptoHasher{},
		SecondFactors: f.store.SecondFactors, Clock: func() time.Time { return f.now },
	})
	_, token, err := half.Auth.LogInWithCode(context.Background(), tfEmail, tfPassword, "123456", "", "")
	if err == nil || token != "" || errors.Is(err, app.ErrInvalidSecondFactor) {
		t.Fatalf("login without the codes port = %q, %v; want an error that is nobody's wrong code", token, err)
	}
}
