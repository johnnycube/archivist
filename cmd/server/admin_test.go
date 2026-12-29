package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

func adminFor(t *testing.T) (app.AdminService, *app.App) {
	t.Helper()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	a := app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Accounts: store.Accounts, Events: store.Events,
		Jobs: store.Jobs, Hasher: crypto.Hasher{}, SignupDisabled: true,
	})
	return a.Admin, a
}

func run(t *testing.T, admin app.AdminService, stdin string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = adminCommand(context.Background(), admin, args, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

func TestAdminCLI(t *testing.T) {
	admin, a := adminFor(t)
	ctx := context.Background()

	if code, out, _ := run(t, admin, ""); code != 0 || !strings.Contains(out, "create-user") {
		t.Errorf("no command = %d %q; want the usage", code, out)
	}
	if code, _, errOut := run(t, admin, "", "frobnicate"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Errorf("unknown command = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, admin, "", "create-user"); code != 2 || !strings.Contains(errOut, "-email") {
		t.Errorf("create-user without -email = %d %q", code, errOut)
	}

	// A generated password is printed once and works.
	code, out, _ := run(t, admin, "", "create-user", "-email", "owner@example.com")
	if code != 0 || !strings.Contains(out, "password: ") {
		t.Fatalf("create-user = %d %q", code, out)
	}
	pw := strings.Fields(out[strings.Index(out, "password: ")+len("password: "):])[0]
	if _, _, err := a.Auth.LogInGuarded(ctx, "owner@example.com", pw, "", ""); err != nil {
		t.Errorf("login with the printed password: %v", err)
	}
	// From stdin, nothing is printed.
	if code, out, _ := run(t, admin, "a-chosen-passphrase\n", "reset-password", "-email", "owner@example.com", "-password-stdin"); code != 0 || strings.Contains(out, "\npassword: ") {
		t.Errorf("reset-password from stdin = %d %q", code, out)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "owner@example.com", "a-chosen-passphrase", "", ""); err != nil {
		t.Errorf("login with the password from stdin: %v", err)
	}
	if code, _, errOut := run(t, admin, "", "create-user", "-email", "owner@example.com"); code != 1 || !strings.Contains(errOut, "exists already") {
		t.Errorf("duplicate create-user = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, admin, "x\n", "reset-password", "-email", "owner@example.com", "-password-stdin"); code != 1 || !strings.Contains(errOut, "password") {
		t.Errorf("weak password = %d %q", code, errOut)
	}

	if code, out, _ := run(t, admin, "", "list-users"); code != 0 || !strings.Contains(out, "owner@example.com") || !strings.Contains(out, "STORED") {
		t.Errorf("list-users = %d %q", code, out)
	}
	if code, out, _ := run(t, admin, "", "list-imports", "-email", "owner@example.com"); code != 0 || !strings.HasPrefix(out, "ID") {
		t.Errorf("list-imports = %d %q", code, out)
	}
	if code, _, errOut := run(t, admin, "", "cancel-import", "-email", "owner@example.com", "-id", "nope"); code != 1 || !strings.Contains(errOut, "no such import") {
		t.Errorf("cancel-import of nothing = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, admin, "", "delete-user", "-email", "owner@example.com"); code != 2 || !strings.Contains(errOut, "-yes") {
		t.Errorf("delete-user without -yes = %d %q", code, errOut)
	}
	if code, _, _ := run(t, admin, "", "delete-user", "-email", "owner@example.com", "-yes"); code != 0 {
		t.Errorf("delete-user = %d", code)
	}
	if code, _, errOut := run(t, admin, "", "delete-user", "-email", "owner@example.com", "-yes"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Errorf("delete-user of a deleted account = %d %q", code, errOut)
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 50 << 30: "50.0 GiB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestAdminUnlinkLogins(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	a := app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Accounts: store.Accounts, Events: store.Events,
		Jobs: store.Jobs, Hasher: crypto.Hasher{},
	})
	owner, token, err := a.Auth.SignUp(ctx, "owner@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	sso, err := store.Users.Create(ctx, "sso@example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct{ user, provider, subject string }{
		{owner.ID, "idp", "1"}, {owner.ID, "idp", "2"}, {owner.ID, "retired", "1"}, {sso.ID, "idp", "3"},
	} {
		if err := store.Users.LinkIdentity(ctx, l.user, l.provider, l.subject, ""); err != nil {
			t.Fatal(err)
		}
	}

	if code, _, errOut := run(t, a.Admin, "", "unlink-logins"); code != 2 || !strings.Contains(errOut, "-email") {
		t.Errorf("unlink-logins without -email = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, a.Admin, "", "unlink-logins", "-email", "nobody@example.com"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Errorf("unlink-logins for an unknown account = %d %q", code, errOut)
	}
	// An account without a password would be locked out: refused, untouched.
	if code, _, errOut := run(t, a.Admin, "", "unlink-logins", "-email", "sso@example.com"); code != 1 || !strings.Contains(errOut, "reset-password") {
		t.Errorf("unlink-logins for a password-less account = %d %q", code, errOut)
	}
	if ids, _ := store.Users.Identities(ctx, sso.ID); len(ids) != 1 {
		t.Errorf("the password-less account's logins = %+v", ids)
	}

	code, out, errOut := run(t, a.Admin, "", "unlink-logins", "-email", "owner@example.com")
	if code != 0 || !strings.Contains(out, "removed 3 ") {
		t.Fatalf("unlink-logins = %d %q %q", code, out, errOut)
	}
	if ids, _ := store.Users.Identities(ctx, owner.ID); len(ids) != 0 {
		t.Errorf("logins left: %+v", ids)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, token); ok {
		t.Error("unlink-logins left the account's session alive")
	}
	if ids, _ := store.Users.Identities(ctx, sso.ID); len(ids) != 1 {
		t.Error("another account's login was removed")
	}
	if code, out, _ := run(t, a.Admin, "", "unlink-logins", "-email", "owner@example.com"); code != 0 || !strings.Contains(out, "removed 0 ") {
		t.Errorf("unlink-logins with nothing linked = %d %q", code, out)
	}
}

func TestAdminDisableTwoFactor(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	a := app.New(app.Deps{
		Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{},
		SecondFactors: store.SecondFactors, Codes: crypto.TOTP{},
	})
	u, _, err := a.Auth.SignUp(ctx, "owner@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	e, err := a.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	code, err := crypto.TOTP{}.Code(e.Secret, time.Now().Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auth.TwoFactorEnable(ctx, u.ID, code); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "owner@example.com", "password123", "", ""); !errors.Is(err, app.ErrSecondFactorRequired) {
		t.Fatalf("login before the reset = %v; want ErrSecondFactorRequired", err)
	}

	if code, _, errOut := run(t, a.Admin, "", "disable-2fa"); code != 2 || !strings.Contains(errOut, "-email") {
		t.Errorf("disable-2fa without -email = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, a.Admin, "", "disable-2fa", "-email", "nobody@example.com"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Errorf("disable-2fa for an unknown account = %d %q", code, errOut)
	}
	if code, out, errOut := run(t, a.Admin, "", "disable-2fa", "-email", "owner@example.com"); code != 0 || !strings.Contains(out, "is off") {
		t.Fatalf("disable-2fa = %d %q %q", code, out, errOut)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "owner@example.com", "password123", "", ""); err != nil {
		t.Errorf("login after the reset = %v", err)
	}
	if code, out, _ := run(t, a.Admin, "", "disable-2fa", "-email", "owner@example.com"); code != 0 || !strings.Contains(out, "nothing changed") {
		t.Errorf("a second disable-2fa = %d %q", code, out)
	}
}

func TestAdminRemovePasskeys(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	// No verifier: the command works on a server that has passkeys off.
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{}, Passkeys: store.Passkeys})
	u, token, err := a.Auth.SignUp(ctx, "owner@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		if _, err := store.Passkeys.Add(ctx, app.Passkey{UserID: u.ID, CredentialID: []byte(id), Record: []byte(`{}`), Name: id}, app.MaxPasskeys); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, errOut := run(t, a.Admin, "", "remove-passkeys"); code != 2 || !strings.Contains(errOut, "-email") {
		t.Errorf("remove-passkeys without -email = %d %q", code, errOut)
	}
	if code, _, errOut := run(t, a.Admin, "", "remove-passkeys", "-email", "nobody@example.com"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Errorf("remove-passkeys for an unknown account = %d %q", code, errOut)
	}
	if code, out, errOut := run(t, a.Admin, "", "remove-passkeys", "-email", "owner@example.com"); code != 0 || !strings.Contains(out, "removed 2 ") {
		t.Fatalf("remove-passkeys = %d %q %q", code, out, errOut)
	}
	if list, _ := store.Passkeys.List(ctx, u.ID); len(list) != 0 {
		t.Errorf("passkeys left: %+v", list)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, token); ok {
		t.Error("remove-passkeys left the account's session alive")
	}
}
