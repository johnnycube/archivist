package crypto_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/porttest"
	"github.com/johnnycube/archivist/internal/app"
)

func key(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(rune(b)), crypto.SealKeyBytes)))
}

func sealer(t *testing.T, current string, previous ...string) *crypto.Sealer {
	t.Helper()
	s, err := crypto.NewSealer(current, previous...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealAndOpen(t *testing.T) {
	s := sealer(t, key('a'))
	sealed, err := s.Seal("JBSWY3DPEHPK3PXP", "user-1")
	if err != nil || !crypto.Sealed(sealed) || strings.Contains(sealed, "JBSWY3DP") {
		t.Fatalf("Seal = %q, %v", sealed, err)
	}
	again, _ := s.Seal("JBSWY3DPEHPK3PXP", "user-1")
	if again == sealed {
		t.Error("two seals of one value are the same: the nonce is not random")
	}
	plain, current, err := s.Open(sealed, "user-1")
	if err != nil || plain != "JBSWY3DPEHPK3PXP" || !current {
		t.Errorf("Open = %q, %v, %v", plain, current, err)
	}
	// Not for another user, not after a change, not with another key.
	if _, _, err := s.Open(sealed, "user-2"); !errors.Is(err, crypto.ErrSealKey) {
		t.Errorf("Open for another user = %v; want ErrSealKey", err)
	}
	flipped := sealed[:len(sealed)-2] + map[bool]string{true: "A", false: "B"}[sealed[len(sealed)-2] != 'A'] + sealed[len(sealed)-1:]
	for _, bad := range []string{flipped, sealed[:len(sealed)-8], "sealed:v1:", "sealed:v1:abc", "sealed:v1:deadbeef:!!!", "sealed:v1:deadbeef:"} {
		if _, _, err := s.Open(bad, "user-1"); !errors.Is(err, crypto.ErrSealKey) {
			t.Errorf("Open(%q) = %v; want ErrSealKey", bad, err)
		}
	}
	if _, _, err := sealer(t, key('b')).Open(sealed, "user-1"); !errors.Is(err, crypto.ErrSealKey) {
		t.Errorf("Open with another key = %v; want ErrSealKey", err)
	}
	// What was never sealed is read as it is, and wants sealing.
	if plain, current, err := s.Open("PLAINSECRET", "user-1"); err != nil || plain != "PLAINSECRET" || current {
		t.Errorf("Open(unsealed) = %q, %v, %v; want it back, not current", plain, current, err)
	}
}

func TestAPreviousKeyOpensAndAsksForSealingAgain(t *testing.T) {
	old := sealer(t, key('a'))
	sealed, _ := old.Seal("SECRET", "u")
	rotated := sealer(t, key('b'), key('a'))
	plain, current, err := rotated.Open(sealed, "u")
	if err != nil || plain != "SECRET" || current {
		t.Fatalf("Open with the previous key = %q, %v, %v; want it open, not current", plain, current, err)
	}
	fresh, _ := rotated.Seal("SECRET", "u")
	if _, _, err := old.Open(fresh, "u"); !errors.Is(err, crypto.ErrSealKey) {
		t.Errorf("the old key opens what the new one sealed: %v", err)
	}
	if id := rotated.KeyID(); len(id) != 8 || !strings.HasPrefix(fresh, "sealed:v1:"+id+":") || id == old.KeyID() {
		t.Errorf("KeyID = %q; sealed value %q", id, fresh)
	}
	if _, current, err := rotated.Open(fresh, "u"); err != nil || !current {
		t.Errorf("Open(sealed with the current key) = %v, %v", current, err)
	}
}

func TestASealerWithoutAKeySealsNothing(t *testing.T) {
	for _, s := range []*crypto.Sealer{sealer(t, ""), nil} {
		if s.Enabled() || s.KeyID() != "" {
			t.Error("a sealer without a key is enabled")
		}
		if got, err := s.Seal("SECRET", "u"); err != nil || got != "SECRET" {
			t.Errorf("Seal = %q, %v; want the value as it is", got, err)
		}
		if plain, current, err := s.Open("SECRET", "u"); err != nil || plain != "SECRET" || !current {
			t.Errorf("Open(unsealed) = %q, %v, %v", plain, current, err)
		}
		sealed, _ := sealer(t, key('a')).Seal("SECRET", "u")
		if _, _, err := s.Open(sealed, "u"); !errors.Is(err, crypto.ErrSealKey) {
			t.Errorf("Open(sealed) without a key = %v; want ErrSealKey", err)
		}
	}
}

func TestNewSealerRefusesBadKeys(t *testing.T) {
	for _, bad := range []string{"not base64 !", base64.StdEncoding.EncodeToString([]byte("short")), base64.StdEncoding.EncodeToString(make([]byte, 33))} {
		if _, err := crypto.NewSealer(bad); err == nil {
			t.Errorf("NewSealer(%q) succeeded", bad)
		}
		if _, err := crypto.NewSealer(key('a'), bad); err == nil {
			t.Errorf("NewSealer with previous %q succeeded", bad)
		}
	}
	if _, err := crypto.NewSealer("", key('a')); err == nil {
		t.Error("a previous key without a current one was accepted")
	}
	raw := strings.TrimRight(key('a'), "=")
	if _, err := crypto.NewSealer(raw); err != nil {
		t.Errorf("a key without padding: %v", err)
	}
}

// The sealing adapter is an app.SecondFactors like the store behind it.
func TestSealedSecondFactorsContract(t *testing.T) {
	for name, s := range map[string]*crypto.Sealer{"with a key": sealer(t, key('a')), "without a key": sealer(t, "")} {
		t.Run(name, func(t *testing.T) {
			porttest.RunSecondFactors(t, func(*testing.T) (app.SecondFactors, porttest.Env, func(*testing.T, string)) {
				store := memory.NewStore(memory.Options{})
				return crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: s}, porttest.EnvFrom(store.Users, store.Accounts, store.Jobs),
					func(t *testing.T, id string) {
						t.Helper()
						if err := store.Users.Delete(context.Background(), id); err != nil {
							t.Fatal(err)
						}
					}
			})
		})
	}
}

func TestSecretsAreSealedInTheStoreAndConvertedOnRead(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	u, err := store.Users.Create(ctx, "me@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	held := func() string {
		t.Helper()
		st, ok, err := store.SecondFactors.Get(ctx, u.ID)
		if err != nil || !ok {
			t.Fatalf("inner Get = %v, %v", ok, err)
		}
		return st.Secret
	}

	// Before there was a key: stored as it is.
	plain := crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: sealer(t, "")}
	if ok, err := plain.Begin(ctx, u.ID, "SECRET", now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := plain.Confirm(ctx, u.ID, "SECRET", 7, []string{"h"}, now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if held() != "SECRET" {
		t.Fatalf("without a key the store holds %q", held())
	}

	// With a key: the first read seals it, and the use cases see no difference.
	a := crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: sealer(t, key('a'))}
	st, ok, err := a.Get(ctx, u.ID)
	if err != nil || !ok || st.Secret != "SECRET" || !st.Confirmed || st.LastStep != 7 || st.RecoveryCodes != 1 {
		t.Fatalf("Get with a key = %+v, %v, %v", st, ok, err)
	}
	first := held()
	if !crypto.Sealed(first) || strings.Contains(first, "SECRET") {
		t.Fatalf("after a read with a key the store holds %q", first)
	}
	if _, _, _ = a.Get(ctx, u.ID); held() != first {
		t.Error("a secret sealed with the current key was sealed again")
	}

	// A new key with the old one as previous: opened, and sealed with the new one.
	b := crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: sealer(t, key('b'), key('a'))}
	if st, _, err := b.Get(ctx, u.ID); err != nil || st.Secret != "SECRET" {
		t.Fatalf("Get after a key change = %+v, %v", st, err)
	}
	if held() == first || !crypto.Sealed(held()) {
		t.Error("the secret was not sealed with the new key")
	}
	// The old key alone no longer opens it; neither does no key. Both fail closed.
	for name, s := range map[string]*crypto.Sealer{"the old key": sealer(t, key('a')), "no key": sealer(t, "")} {
		lost := crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: s}
		if _, _, err := lost.Get(ctx, u.ID); !errors.Is(err, crypto.ErrSealKey) {
			t.Errorf("Get with %s = %v; want ErrSealKey", name, err)
		}
		// What the operator does then still works.
		if _, err := lost.UseStep(ctx, u.ID, 8); err != nil {
			t.Errorf("UseStep with %s: %v", name, err)
		}
	}
	// A sealed secret moved into another user's row does not open there.
	other, _ := store.Users.Create(ctx, "other@example.com", "hash")
	if ok, err := store.SecondFactors.Begin(ctx, other.ID, held(), now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, _, err := b.Get(ctx, other.ID); !errors.Is(err, crypto.ErrSealKey) {
		t.Errorf("a secret copied into another user's row = %v; want ErrSealKey", err)
	}
	keyless := crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: sealer(t, "")}
	if was, err := keyless.Remove(ctx, u.ID); err != nil || !was {
		t.Errorf("Remove without the key = %v, %v; want it removed", was, err)
	}
}

// A login whose second factor cannot be read is refused, never let through
// on the password alone — and the operator's reset still works.
func TestALostKeyFailsTheLoginClosed(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	newApp := func(s *crypto.Sealer) *app.App {
		return app.New(app.Deps{
			Users: store.Users, Sessions: store.Sessions, Hasher: crypto.Hasher{}, Codes: crypto.TOTP{},
			SecondFactors: crypto.SealedSecondFactors{Inner: store.SecondFactors, Sealer: s},
		})
	}
	a := newApp(sealer(t, key('a')))
	u, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	e, err := a.Auth.TwoFactorSetup(ctx, u.ID, app.Confirmation{Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	code := func() string {
		c, err := crypto.TOTP{}.Code(e.Secret, time.Now().Unix()/30)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if _, err := a.Auth.TwoFactorEnable(ctx, u.ID, code()); err != nil {
		t.Fatal(err)
	}

	lost := newApp(sealer(t, ""))
	for _, c := range []string{"", code()} {
		_, token, err := lost.Auth.LogInWithCode(ctx, "me@example.com", "password123", c, "", "")
		if !errors.Is(err, crypto.ErrSealKey) || token != "" {
			t.Errorf("login with code %q and no key = %q, %v; want ErrSealKey and no session", c, token, err)
		}
	}
	if was, err := lost.Admin.DisableTwoFactor(ctx, "me@example.com"); err != nil || !was {
		t.Fatalf("DisableTwoFactor without the key = %v, %v", was, err)
	}
	if _, token, err := lost.Auth.LogInWithCode(ctx, "me@example.com", "password123", "", "", ""); err != nil || token == "" {
		t.Errorf("login after the operator's reset = %v", err)
	}
}
