package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

// brokenRevoke is a session store whose RevokeUser fails: the database went
// away between two steps of a use case.
type brokenRevoke struct{ app.Sessions }

func (brokenRevoke) RevokeUser(context.Context, string) error {
	return errors.New("connection lost")
}

// A password change that fails half-way must not leave the sessions of
// whoever knew the old password alive beside the new one: the store replaces
// the password and ends the sessions in one step.
func TestPasswordChangeNeverLeavesOldSessionsBesideTheNewPassword(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(a *app.App, userID string) error{
		"the owner's change": func(a *app.App, userID string) error {
			_, err := a.Auth.ChangePassword(ctx, userID, app.Confirmation{Password: "password123"}, "another-password-1")
			return err
		},
		"the operator's reset": func(a *app.App, _ string) error {
			return a.Admin.ResetPassword(ctx, "me@example.com", "another-password-1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
			a := app.New(app.Deps{Users: store.Users, Sessions: brokenRevoke{store.Sessions}, Hasher: cryptoHasher{}})
			me, intruder, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
			if err != nil {
				t.Fatal(err)
			}
			if err := change(a, me.ID); err == nil {
				t.Fatal("the change reported success although ending the sessions failed")
			}
			// Whatever the caller was told: where the new password is in
			// force, the old sessions are not.
			u, _, _ := store.Users.ByID(ctx, me.ID)
			_, live, err := a.Auth.Authenticate(ctx, intruder)
			if err != nil {
				t.Fatal(err)
			}
			if u.PasswordHash != "H:another-password-1" {
				t.Fatalf("hash = %q; want the new password stored (the store's step succeeded)", u.PasswordHash)
			}
			if live {
				t.Error("the new password is in force and a session from before it is still alive")
			}
		})
	}
}

// changingHasher changes the account's password while a login is verifying
// the old one: the slow hash is the window.
type changingHasher struct {
	cryptoHasher
	during func()
}

func (h *changingHasher) Verify(enc, pw string) bool {
	ok := h.cryptoHasher.Verify(enc, pw)
	if f := h.during; f != nil {
		h.during = nil
		f()
	}
	return ok
}

// A login that verified the old password while the password was being
// changed gets no session: the change ended the sessions there were, and
// this one would be the first of the old password's after it.
func TestLoginOvertakenByAPasswordChangeGetsNoSession(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	rec := &recordingSessions{Sessions: store.Sessions}
	hasher := &changingHasher{}
	a := app.New(app.Deps{Users: store.Users, Sessions: rec, Hasher: hasher, Attempts: store.Attempts})
	if _, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123"); err != nil {
		t.Fatal(err)
	}
	hasher.during = func() {
		if err := a.Admin.ResetPassword(ctx, "me@example.com", "another-password-1"); err != nil {
			t.Error(err)
		}
	}
	u, token, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "203.0.113.1")
	if !errors.Is(err, app.ErrInvalidCredentials) || token != "" || u.ID != "" {
		t.Errorf("login overtaken by a reset = %+v, %q, %v; want ErrInvalidCredentials and nothing else", u, token, err)
	}
	for _, hash := range rec.hashes {
		if _, live, _ := store.Sessions.Lookup(ctx, hash, time.Now()); live {
			t.Error("a session created on the strength of the old password is alive")
		}
	}
	// The new password logs in; so does a login that is overtaken by nothing.
	if _, _, err := a.Auth.LogInGuarded(ctx, "me@example.com", "another-password-1", "", "203.0.113.1"); err != nil {
		t.Errorf("login with the new password = %v", err)
	}
}

// rehashingHasher wants every hash upgraded and salts each differently, as
// two concurrent logins' re-hashes of one password are.
type rehashingHasher struct {
	n      int
	during func()
}

func (h *rehashingHasher) Hash(pw string) (string, error) {
	h.n++
	return "H:" + pw + "#" + string(rune('a'+h.n)), nil
}

func (h *rehashingHasher) Verify(enc, pw string) bool {
	ok := len(enc) > 2 && enc[:len(enc)-2] == "H:"+pw
	if f := h.during; f != nil {
		h.during = nil
		f()
	}
	return ok
}
func (*rehashingHasher) NeedsRehash(string) bool { return true }

// Another login's re-hash of the SAME password in that window is no change of
// password: the login stands.
func TestLoginOvertakenByARehashOfTheSamePasswordStands(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	hasher := &rehashingHasher{}
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: hasher, Attempts: store.Attempts})
	me, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	hasher.during = func() {
		old, _, _ := store.Users.PasswordHash(ctx, me.ID)
		if ok, err := store.Users.UpgradeHash(ctx, me.ID, old, "H:password123#z"); !ok || err != nil {
			t.Error(ok, err)
		}
	}
	if _, token, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "203.0.113.1"); err != nil || token == "" {
		t.Errorf("login overtaken by a re-hash = %q, %v; want it to stand", token, err)
	}
}

// A login that verified the old password, and whose hash wants upgrading,
// must not write the old password back over one changed meanwhile.
func TestHashUpgradeDoesNotUndoAPasswordChange(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	hasher := &rehashingHasher{}
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: hasher, Attempts: store.Attempts})
	me, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	hasher.during = func() {
		if err := a.Admin.ResetPassword(ctx, "me@example.com", "another-password-1"); err != nil {
			t.Error(err)
		}
	}
	if _, token, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "203.0.113.1"); !errors.Is(err, app.ErrInvalidCredentials) || token != "" {
		t.Errorf("login with the old password, overtaken by a reset = %q, %v; want ErrInvalidCredentials", token, err)
	}
	hash, _, _ := store.Users.PasswordHash(ctx, me.ID)
	if !hasher.Verify(hash, "another-password-1") || hasher.Verify(hash, "password123") {
		t.Errorf("stored hash = %q; want the new password's, not a re-hash of the old", hash)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "203.0.113.1"); !errors.Is(err, app.ErrInvalidCredentials) {
		t.Errorf("the old password afterwards = %v; want ErrInvalidCredentials", err)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "me@example.com", "another-password-1", "", "203.0.113.1"); err != nil {
		t.Errorf("the new password afterwards = %v", err)
	}
}

// A change confirmed with the old password while the operator resets it must
// not replace the operator's: whoever knew the old password gets nothing.
func TestPasswordChangeConfirmedWithAReplacedPasswordIsRefused(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	hasher := &changingHasher{}
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: hasher, Attempts: store.Attempts})
	me, intruder, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	hasher.during = func() { // while the old password is being verified
		if err := a.Admin.ResetPassword(ctx, "me@example.com", "the-operators-choice-1"); err != nil {
			t.Error(err)
		}
	}
	token, err := a.Auth.ChangePassword(ctx, me.ID, app.Confirmation{Password: "password123", SessionToken: intruder}, "the-intruders-choice-1")
	if !errors.Is(err, app.ErrInvalidCredentials) || token != "" {
		t.Errorf("ChangePassword overtaken by a reset = %q, %v; want ErrInvalidCredentials", token, err)
	}
	if hash, _, _ := store.Users.PasswordHash(ctx, me.ID); hash != "H:the-operators-choice-1" {
		t.Errorf("hash = %q; want the operator's password in force", hash)
	}
	if _, live, _ := a.Auth.Authenticate(ctx, intruder); live {
		t.Error("the session from before the reset is alive")
	}
}
