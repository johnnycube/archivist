package app_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

const resetURL = "https://archive.example.com"

// outbox is a Mailer that keeps what it is given.
type outbox struct {
	mu   sync.Mutex
	sent []app.Mail
	err  error
}

func (o *outbox) Send(_ context.Context, m app.Mail) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return o.err
	}
	o.sent = append(o.sent, m)
	return nil
}

func (o *outbox) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.sent)
}

type resetApp struct {
	*app.App
	store *memory.Store
	mail  *outbox
	now   time.Time
}

// newResetApp is an App with password reset on; background work runs at once.
func newResetApp(t *testing.T) *resetApp {
	t.Helper()
	f := &resetApp{store: memory.NewStore(memory.Options{SessionTTL: time.Hour}), mail: &outbox{}, now: time.Now().UTC().Truncate(time.Second)}
	f.App = app.New(app.Deps{
		Users: f.store.Users, Sessions: f.store.Sessions, Hasher: cryptoHasher{}, Audit: f.store.Audit,
		Attempts: f.store.Attempts, SecondFactors: f.store.SecondFactors, Codes: crypto.TOTP{},
		Passkeys: f.store.Passkeys, Mailer: f.mail, PublicURL: resetURL,
		Background: func(task func()) { task() },
		Clock:      func() time.Time { return f.now },
	})
	return f
}

var resetLink = regexp.MustCompile(`https://archive\.example\.com/reset-password#token=([A-Z2-7]+)\n`)

// request asks for a link for email and returns the token of the mail that
// came, "" when none did.
func (f *resetApp) request(t *testing.T, email string) string {
	t.Helper()
	before := f.mail.count()
	if err := f.Auth.RequestPasswordReset(pkCtx, email, "client-"+email); err != nil {
		t.Fatalf("RequestPasswordReset(%q): %v", email, err)
	}
	if f.mail.count() == before {
		return ""
	}
	m := f.mail.sent[len(f.mail.sent)-1]
	found := resetLink.FindStringSubmatch(m.Text)
	if found == nil {
		t.Fatalf("no link in the mail:\n%s", m.Text)
	}
	return found[1]
}

// logsIn reports whether password logs me@example.com in.
func (f *resetApp) logsIn(password string) bool {
	_, token, err := f.Auth.LogInGuarded(pkCtx, "me@example.com", password, "", "c")
	return err == nil && token != ""
}

func TestAResetLinkReplacesThePasswordOnce(t *testing.T) {
	f := newResetApp(t)
	u, session, err := f.Auth.SignUp(pkCtx, "Me@Example.com", tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	token := f.request(t, " me@example.COM ")
	if token == "" {
		t.Fatal("no mail for a known address")
	}
	m := f.mail.sent[0]
	if m.To != "me@example.com" || !strings.Contains(m.Subject, "Reset") || !strings.Contains(m.Text, "30 minutes") || strings.Contains(m.Text, tfPassword) {
		t.Errorf("mail = %+v", m)
	}

	if err := f.Auth.ResetPassword(pkCtx, token, "a-new-password-1"); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if f.logsIn(tfPassword) || !f.logsIn("a-new-password-1") {
		t.Error("after the reset: the old password logs in, or the new one does not")
	}
	// It logged nobody in and ended what was logged in.
	if _, ok, _ := f.Auth.Authenticate(pkCtx, session); ok {
		t.Error("the session from before the reset is alive")
	}
	if err := f.Auth.ResetPassword(pkCtx, token, "another-password-2"); !errors.Is(err, app.ErrPasswordResetExpired) {
		t.Errorf("the link a second time = %v; want ErrPasswordResetExpired", err)
	}
	entries, _ := f.Auth.Activity(pkCtx, u.ID)
	var recorded bool
	for _, e := range entries {
		recorded = recorded || e.Action == app.AuditPasswordResetByMail
	}
	if !recorded {
		t.Errorf("the reset is not in the activity log: %+v", entries)
	}
}

func TestARequestAnswersTheSameForEveryAddress(t *testing.T) {
	f := newResetApp(t)
	if _, _, err := f.Auth.SignUp(pkCtx, "me@example.com", tfPassword); err != nil {
		t.Fatal(err)
	}
	// An account an identity provider created has no password to reset.
	if _, err := f.store.Users.Create(pkCtx, "sso@example.com", ""); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"nobody@example.com", "sso@example.com"} {
		if token := f.request(t, email); token != "" {
			t.Errorf("a mail went to %s", email)
		}
	}
	for _, bad := range []string{"", "not an address", "a@b\r\nBcc: x@example.com"} {
		if err := f.Auth.RequestPasswordReset(pkCtx, bad, "c"); !errors.Is(err, app.ErrInvalidEmail) {
			t.Errorf("RequestPasswordReset(%q) = %v; want ErrInvalidEmail", bad, err)
		}
	}
	if f.mail.count() != 0 {
		t.Errorf("%d mails sent", f.mail.count())
	}
	// A mail server that refuses is the server's problem, not the answer's.
	f.mail.err = errors.New("relay access denied")
	if err := f.Auth.RequestPasswordReset(pkCtx, "me@example.com", "c2"); err != nil {
		t.Errorf("with a failing mail server = %v; want nil", err)
	}
}

func TestResetLinksExpire(t *testing.T) {
	f := newResetApp(t)
	if _, _, err := f.Auth.SignUp(pkCtx, "me@example.com", tfPassword); err != nil {
		t.Fatal(err)
	}
	expired := func(t *testing.T, token string) {
		t.Helper()
		if err := f.Auth.ResetPassword(pkCtx, token, "a-new-password-1"); !errors.Is(err, app.ErrPasswordResetExpired) {
			t.Errorf("ResetPassword = %v; want ErrPasswordResetExpired", err)
		}
		if f.logsIn("a-new-password-1") {
			t.Error("the password was replaced all the same")
		}
	}
	t.Run("with time", func(t *testing.T) {
		token := f.request(t, "me@example.com")
		f.now = f.now.Add(app.PasswordResetWindow + time.Second)
		expired(t, token)
	})
	t.Run("an unknown or empty token", func(t *testing.T) {
		expired(t, "AAAAAAAAAAAAAAAAAAAAAAAAAA")
		expired(t, "")
	})
	t.Run("a passkey ceremony's token is no reset link", func(t *testing.T) {
		u, _, _ := f.store.Users.ByEmail(pkCtx, "me@example.com")
		for _, kind := range []string{app.CeremonyPasskeyLogin, app.CeremonyPasskeyRegister} {
			key := app.HashSessionTokenForTest("OTHER" + kind)
			if err := f.store.Passkeys.PutCeremony(pkCtx, key, app.Ceremony{Kind: kind, UserID: u.ID, State: []byte("x"), Expires: f.now.Add(time.Minute)}, f.now); err != nil {
				t.Fatal(err)
			}
			expired(t, "OTHER"+kind)
		}
	})
	t.Run("when the password was changed since", func(t *testing.T) {
		f.now = f.now.Add(time.Hour) // past the request throttle
		token := f.request(t, "me@example.com")
		u, _, _ := f.store.Users.ByEmail(pkCtx, "me@example.com")
		if _, err := f.Auth.ChangePassword(pkCtx, u.ID, app.Confirmation{Password: tfPassword}, "changed-password-9"); err != nil {
			t.Fatal(err)
		}
		expired(t, token)
	})
	t.Run("when another link was used first", func(t *testing.T) {
		f.now = f.now.Add(time.Hour)
		first, second := f.request(t, "me@example.com"), f.request(t, "me@example.com")
		if first == "" || second == "" || first == second {
			t.Fatalf("tokens %q, %q", first, second)
		}
		if err := f.Auth.ResetPassword(pkCtx, second, "second-link-password-3"); err != nil {
			t.Fatal(err)
		}
		expired(t, first)
	})
	t.Run("when the account is gone", func(t *testing.T) {
		f.now = f.now.Add(time.Hour)
		token := f.request(t, "me@example.com")
		u, _, _ := f.store.Users.ByEmail(pkCtx, "me@example.com")
		if err := f.store.Users.Delete(pkCtx, u.ID); err != nil {
			t.Fatal(err)
		}
		if err := f.Auth.ResetPassword(pkCtx, token, "a-new-password-1"); !errors.Is(err, app.ErrPasswordResetExpired) {
			t.Errorf("ResetPassword = %v; want ErrPasswordResetExpired", err)
		}
	})
}

func TestAWeakPasswordDoesNotUseUpTheLink(t *testing.T) {
	f := newResetApp(t)
	if _, _, err := f.Auth.SignUp(pkCtx, "me@example.com", tfPassword); err != nil {
		t.Fatal(err)
	}
	token := f.request(t, "me@example.com")
	for _, weak := range []string{"short", "me@example.com", "aaaaaaaaaaaa"} {
		if err := f.Auth.ResetPassword(pkCtx, token, weak); !errors.Is(err, app.ErrWeakPassword) {
			t.Errorf("ResetPassword(%q) = %v; want ErrWeakPassword", weak, err)
		}
	}
	if !f.logsIn(tfPassword) {
		t.Error("a refused password changed the password")
	}
	// Put back with its own deadline, not a new one.
	f.now = f.now.Add(app.PasswordResetWindow - time.Minute)
	if err := f.Auth.ResetPassword(pkCtx, token, "me@example.com"); !errors.Is(err, app.ErrWeakPassword) {
		t.Fatal(err)
	}
	if err := f.Auth.ResetPassword(pkCtx, token, "a-new-password-1"); err != nil {
		t.Errorf("the link after refused passwords = %v", err)
	}
}

func TestResetRequestsAreLimited(t *testing.T) {
	f := newResetApp(t)
	if _, _, err := f.Auth.SignUp(pkCtx, "me@example.com", tfPassword); err != nil {
		t.Fatal(err)
	}
	// Per address: the mails stop, the answer stays.
	for i := range app.MaxPasswordResetMails + 4 {
		if err := f.Auth.RequestPasswordReset(pkCtx, "me@example.com", "client-"+string(rune('a'+i))); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if f.mail.count() != app.MaxPasswordResetMails {
		t.Errorf("%d mails to one address; want %d", f.mail.count(), app.MaxPasswordResetMails)
	}
	// Per client: refused, whatever the address — also unknown ones.
	var tooMany *app.TooManyAttemptsError
	for i := range app.MaxPasswordResetRequests {
		if err := f.Auth.RequestPasswordReset(pkCtx, "nobody"+string(rune('a'+i))+"@example.com", "one-client"); err != nil {
			t.Fatalf("request %d of one client: %v", i, err)
		}
	}
	if err := f.Auth.RequestPasswordReset(pkCtx, "nobody@example.com", "one-client"); !errors.As(err, &tooMany) || tooMany.RetryAfter <= 0 {
		t.Errorf("one more of that client = %v; want TooManyAttemptsError", err)
	}
	// Both free up with time.
	f.now = f.now.Add(app.LoginAttemptWindow + time.Second)
	if token := f.request(t, "me@example.com"); token == "" {
		t.Error("no mail after the window")
	}
	if err := f.Auth.RequestPasswordReset(pkCtx, "nobody@example.com", "one-client"); err != nil {
		t.Errorf("the client after the window = %v", err)
	}
}

func TestAResetLeavesTheSecondFactorOn(t *testing.T) {
	f := newResetApp(t)
	u, _, err := f.Auth.SignUp(pkCtx, "me@example.com", tfPassword)
	if err != nil {
		t.Fatal(err)
	}
	e, err := f.Auth.TwoFactorSetup(pkCtx, u.ID, app.Confirmation{Password: tfPassword})
	if err != nil {
		t.Fatal(err)
	}
	code, _ := crypto.TOTP{}.Code(e.Secret, f.now.Unix()/30)
	if _, err := f.Auth.TwoFactorEnable(pkCtx, u.ID, code); err != nil {
		t.Fatal(err)
	}
	if err := f.Auth.ResetPassword(pkCtx, f.request(t, "me@example.com"), "a-new-password-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Auth.LogInWithCode(pkCtx, "me@example.com", "a-new-password-1", "", "", "c"); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Errorf("login with the new password alone = %v; want ErrSecondFactorRequired", err)
	}
}

func TestPasswordResetIsOffWithoutMailOrAddress(t *testing.T) {
	store := memory.NewStore(memory.Options{})
	for name, d := range map[string]app.Deps{
		"no mailer":      {PublicURL: resetURL, Passkeys: store.Passkeys},
		"no address":     {Mailer: &outbox{}, Passkeys: store.Passkeys},
		"no token store": {Mailer: &outbox{}, PublicURL: resetURL},
	} {
		d.Users, d.Sessions, d.Hasher = store.Users, store.Sessions, cryptoHasher{}
		a := app.New(d)
		if a.Auth.PasswordResetEnabled() {
			t.Errorf("%s: enabled", name)
		}
		if err := a.Auth.RequestPasswordReset(pkCtx, "me@example.com", "c"); !errors.Is(err, app.ErrPasswordResetUnavailable) {
			t.Errorf("%s: RequestPasswordReset = %v", name, err)
		}
		if err := a.Auth.ResetPassword(pkCtx, "TOKEN", "a-new-password-1"); !errors.Is(err, app.ErrPasswordResetUnavailable) {
			t.Errorf("%s: ResetPassword = %v", name, err)
		}
	}
}

// Without Deps.Background the work runs beside the answer.
func TestARequestDoesItsWorkInTheBackground(t *testing.T) {
	store := memory.NewStore(memory.Options{})
	mail := &outbox{}
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}, Passkeys: store.Passkeys, Mailer: mail, PublicURL: resetURL})
	if _, _, err := a.Auth.SignUp(pkCtx, "me@example.com", tfPassword); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(pkCtx)
	if err := a.Auth.RequestPasswordReset(ctx, "me@example.com", "c"); err != nil {
		t.Fatal(err)
	}
	cancel() // the request is over; the mail is sent all the same
	for deadline := time.Now().Add(5 * time.Second); mail.count() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no mail")
		}
	}
}
