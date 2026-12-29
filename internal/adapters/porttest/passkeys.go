package porttest

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// PasskeyStore is RunPasskeys' factory: a fresh, empty store, the Env its
// users come from, and a way to delete one of those users.
type PasskeyStore = func(t *testing.T) (p app.Passkeys, env Env, deleteUser func(t *testing.T, userID string))

// RunPasskeys checks an app.Passkeys implementation.
func RunPasskeys(t *testing.T, newStore PasskeyStore) {
	t.Run("a passkey is stored for its user and found by its credential", func(t *testing.T) { passkeysAddListFind(t, newStore) })
	t.Run("a credential is stored once, and a user holds only so many", func(t *testing.T) { passkeysLimits(t, newStore) })
	t.Run("use and removal reach only the owner's passkeys", func(t *testing.T) { passkeysScoped(t, newStore) })
	t.Run("a ceremony is taken once and not after it expired", func(t *testing.T) { passkeysCeremonies(t, newStore) })
	t.Run("of concurrent takes one wins, and a later put sweeps", func(t *testing.T) { passkeysCeremoniesOnceAndSwept(t, newStore) })
	t.Run("nothing is kept for a user that is gone", func(t *testing.T) { passkeysFollowUser(t, newStore) })
}

var passkeyT0 = time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)

func addPasskey(t *testing.T, p app.Passkeys, userID, credential, name string, at time.Time) string {
	t.Helper()
	id, err := p.Add(ctx, app.Passkey{
		UserID: userID, CredentialID: []byte(credential), Record: []byte(`{"n": 1}`), Name: name, CreatedAt: at,
	}, 20)
	if err != nil || id == "" {
		t.Fatalf("Add(%s) = %q, %v", credential, id, err)
	}
	return id
}

func passkeysAddListFind(t *testing.T, newStore PasskeyStore) {
	p, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	second := addPasskey(t, p, alice, "cred-2", "Phone", passkeyT0.Add(time.Hour))
	first := addPasskey(t, p, alice, "cred-1\x00\xff", "Laptop", passkeyT0)
	addPasskey(t, p, bob, "cred-bob", "Bob's", passkeyT0)

	list, err := p.List(ctx, alice)
	if err != nil || len(list) != 2 || list[0].ID != first || list[1].ID != second {
		t.Fatalf("List = %+v, %v; want Laptop, then Phone", list, err)
	}
	got := list[0]
	if got.UserID != alice || string(got.CredentialID) != "cred-1\x00\xff" || got.Name != "Laptop" ||
		!got.CreatedAt.Equal(passkeyT0) || !got.LastUsedAt.IsZero() || !bytes.Contains(got.Record, []byte(`"n"`)) {
		t.Errorf("stored passkey = %+v", got)
	}
	found, ok, err := p.ByCredential(ctx, []byte("cred-1\x00\xff"))
	if err != nil || !ok || found.ID != first || found.UserID != alice {
		t.Errorf("ByCredential = %+v, %v, %v", found, ok, err)
	}
	if _, ok, err := p.ByCredential(ctx, []byte("cred-1")); err != nil || ok {
		t.Errorf("ByCredential(a prefix) = %v, %v; want not found", ok, err)
	}
	for _, id := range []string{"", "not-an-id", "00000000-0000-4000-8000-000000000000"} {
		if list, err := p.List(ctx, id); err != nil || len(list) != 0 {
			t.Errorf("List(%q) = %v, %v; want nothing", id, list, err)
		}
	}
}

func passkeysLimits(t *testing.T, newStore PasskeyStore) {
	p, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	addPasskey(t, p, alice, "cred-1", "one", passkeyT0)
	// The same credential again, for its owner or for somebody else.
	for _, user := range []string{alice, bob} {
		_, err := p.Add(ctx, app.Passkey{UserID: user, CredentialID: []byte("cred-1"), Record: []byte(`{}`), Name: "again", CreatedAt: passkeyT0}, 20)
		if !errors.Is(err, app.ErrPasskeyExists) {
			t.Errorf("Add(a stored credential) = %v; want ErrPasskeyExists", err)
		}
	}
	if list, _ := p.List(ctx, bob); len(list) != 0 {
		t.Errorf("bob holds %d passkeys after a refused Add", len(list))
	}
	// Many at once against a limit of 3: alice ends with exactly 3.
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = p.Add(ctx, app.Passkey{UserID: alice, CredentialID: fmt.Appendf(nil, "x-%d", i), Record: []byte(`{}`), Name: "n", CreatedAt: passkeyT0}, 3)
		})
	}
	wg.Wait()
	full := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, app.ErrTooManyPasskeys):
			full++
		case err != nil:
			t.Errorf("Add at the limit: %v", err)
		}
	}
	if list, _ := p.List(ctx, alice); len(list) != 3 || full != 6 {
		t.Errorf("alice holds %d passkeys, %d refused; want 3 and 6", len(list), full)
	}
	// A full account is told that first, also for a credential that is known.
	if _, err := p.Add(ctx, app.Passkey{UserID: alice, CredentialID: []byte("cred-1"), Record: []byte(`{}`), CreatedAt: passkeyT0}, 3); !errors.Is(err, app.ErrTooManyPasskeys) {
		t.Errorf("Add(a stored credential) to a full account = %v; want ErrTooManyPasskeys", err)
	}
	for _, id := range []string{"not-an-id", "00000000-0000-4000-8000-000000000000"} {
		if _, err := p.Add(ctx, app.Passkey{UserID: id, CredentialID: []byte("c"), Record: []byte(`{}`), CreatedAt: passkeyT0}, 3); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("Add for user %q = %v; want ErrNotFound", id, err)
		}
	}
}

func passkeysScoped(t *testing.T, newStore PasskeyStore) {
	p, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	mine := addPasskey(t, p, alice, "cred-a", "mine", passkeyT0)
	other := addPasskey(t, p, alice, "cred-a2", "other", passkeyT0)
	bobs := addPasskey(t, p, bob, "cred-b", "bob's", passkeyT0)

	used := passkeyT0.Add(48 * time.Hour)
	ok, err := p.Used(ctx, alice, mine, []byte(`{"n": 2}`), used)
	must(t, ok, err, "Used(own passkey)")
	for _, tc := range [][2]string{{bob, mine}, {alice, bobs}, {alice, "not-an-id"}, {"not-an-id", mine}} {
		ok, err := p.Used(ctx, tc[0], tc[1], []byte(`{"n": 9}`), used)
		mustNot(t, ok, err, "Used(not this user's)")
		ok, err = p.Remove(ctx, tc[0], tc[1])
		mustNot(t, ok, err, "Remove(not this user's)")
	}
	got, _, _ := p.ByCredential(ctx, []byte("cred-a"))
	if !got.LastUsedAt.Equal(used) || !bytes.Contains(got.Record, []byte("2")) {
		t.Errorf("after Used: %+v", got)
	}
	if b, _, _ := p.ByCredential(ctx, []byte("cred-b")); !b.LastUsedAt.IsZero() || bytes.Contains(b.Record, []byte("9")) {
		t.Errorf("bob's passkey changed: %+v", b)
	}
	ok, err = p.Remove(ctx, alice, mine)
	must(t, ok, err, "Remove(own passkey)")
	ok, err = p.Remove(ctx, alice, mine)
	mustNot(t, ok, err, "Remove(again)")
	if _, ok, _ := p.ByCredential(ctx, []byte("cred-a")); ok {
		t.Error("a removed passkey is still found")
	}
	addPasskey(t, p, alice, "cred-a", "back", passkeyT0) // its credential can be registered again
	if n, err := p.RemoveAll(ctx, alice); err != nil || n != 2 {
		t.Errorf("RemoveAll = %d, %v; want 2 (%s and the new one)", n, err, other)
	}
	if n, err := p.RemoveAll(ctx, alice); err != nil || n != 0 {
		t.Errorf("RemoveAll again = %d, %v", n, err)
	}
	if list, _ := p.List(ctx, bob); len(list) != 1 {
		t.Errorf("bob holds %d passkeys after alice's RemoveAll; want 1", len(list))
	}
}

func passkeysCeremonies(t *testing.T, newStore PasskeyStore) {
	p, env, _ := newStore(t)
	alice := env.NewUser(t)
	exp := passkeyT0.Add(5 * time.Minute)
	put := func(key string, c app.Ceremony, now time.Time) {
		t.Helper()
		if err := p.PutCeremony(ctx, key, c, now); err != nil {
			t.Fatalf("PutCeremony(%s): %v", key, err)
		}
	}
	put("k-login", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte{0, 1, 0xff}, Expires: exp}, passkeyT0)
	put("k-reg", app.Ceremony{Kind: app.CeremonyPasskeyRegister, UserID: alice, State: []byte("s"), Expires: exp}, passkeyT0)
	put("k-late", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte("s"), Expires: exp}, passkeyT0)

	c, ok, err := p.TakeCeremony(ctx, "k-reg", passkeyT0.Add(time.Minute))
	if err != nil || !ok || c.Kind != app.CeremonyPasskeyRegister || c.UserID != alice || string(c.State) != "s" || !c.Expires.Equal(exp) {
		t.Fatalf("TakeCeremony = %+v, %v, %v", c, ok, err)
	}
	if _, ok, err := p.TakeCeremony(ctx, "k-reg", passkeyT0.Add(time.Minute)); err != nil || ok {
		t.Errorf("a ceremony was taken twice (%v, %v)", ok, err)
	}
	if _, ok, err := p.TakeCeremony(ctx, "k-none", passkeyT0); err != nil || ok {
		t.Errorf("an unknown ceremony was found (%v, %v)", ok, err)
	}
	if _, ok, err := p.TakeCeremony(ctx, "k-late", exp.Add(time.Second)); err != nil || ok {
		t.Errorf("an expired ceremony was taken (%v, %v)", ok, err)
	}
}

func passkeysCeremoniesOnceAndSwept(t *testing.T, newStore PasskeyStore) {
	p, _, _ := newStore(t)
	exp := passkeyT0.Add(5 * time.Minute)
	put := func(key string, c app.Ceremony, now time.Time) {
		t.Helper()
		if err := p.PutCeremony(ctx, key, c, now); err != nil {
			t.Fatalf("PutCeremony(%s): %v", key, err)
		}
	}
	put("k-login", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte{0, 1, 0xff}, Expires: exp}, passkeyT0)
	// Of many answers to one challenge, one gets it.
	var wg sync.WaitGroup
	got := make([]bool, 8)
	for i := range got {
		wg.Go(func() { _, got[i], _ = p.TakeCeremony(ctx, "k-login", passkeyT0) })
	}
	wg.Wait()
	n := 0
	for _, ok := range got {
		if ok {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d of 8 concurrent takes got the ceremony; want 1", n)
	}
	// A later Put sweeps what expired; the same key can be written again.
	put("k-old", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte("old"), Expires: exp}, passkeyT0)
	put("k-new", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte("new"), Expires: exp.Add(time.Hour)}, exp.Add(time.Minute))
	put("k-new", app.Ceremony{Kind: app.CeremonyPasskeyLogin, State: []byte("newer"), Expires: exp.Add(time.Hour)}, exp.Add(time.Minute))
	if _, ok, _ := p.TakeCeremony(ctx, "k-old", passkeyT0); ok {
		t.Error("an expired ceremony survived a later PutCeremony")
	}
	if c, ok, _ := p.TakeCeremony(ctx, "k-new", exp.Add(time.Minute)); !ok || string(c.State) != "newer" {
		t.Errorf("rewritten ceremony = %+v, %v", c, ok)
	}
}

func passkeysFollowUser(t *testing.T, newStore PasskeyStore) {
	p, env, deleteUser := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	addPasskey(t, p, alice, "cred-a", "a", passkeyT0)
	addPasskey(t, p, bob, "cred-b", "b", passkeyT0)
	exp := passkeyT0.Add(time.Minute)
	if err := p.PutCeremony(ctx, "k", app.Ceremony{Kind: app.CeremonyPasskeyRegister, UserID: alice, State: []byte("s"), Expires: exp}, passkeyT0); err != nil {
		t.Fatal(err)
	}
	deleteUser(t, alice)
	if _, ok, err := p.ByCredential(ctx, []byte("cred-a")); err != nil || ok {
		t.Errorf("a deleted user's passkey is still found (%v, %v)", ok, err)
	}
	if _, ok, err := p.TakeCeremony(ctx, "k", passkeyT0); err != nil || ok {
		t.Errorf("a deleted user's ceremony is still there (%v, %v)", ok, err)
	}
	if _, err := p.Add(ctx, app.Passkey{UserID: alice, CredentialID: []byte("cred-a"), Record: []byte(`{}`), CreatedAt: passkeyT0}, 20); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("Add for a deleted user = %v; want ErrNotFound", err)
	}
	if err := p.PutCeremony(ctx, "k2", app.Ceremony{Kind: app.CeremonyPasskeyRegister, UserID: alice, State: []byte("s"), Expires: exp}, passkeyT0); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("PutCeremony for a deleted user = %v; want ErrNotFound", err)
	}
	if list, _ := p.List(ctx, bob); len(list) != 1 {
		t.Errorf("bob holds %d passkeys after alice was deleted; want 1", len(list))
	}
}
