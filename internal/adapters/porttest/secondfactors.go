package porttest

import (
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// SecondFactorStore is RunSecondFactors' factory: a fresh, empty store, the
// Env its users come from, and a way to delete one of those users.
type SecondFactorStore = func(t *testing.T) (f app.SecondFactors, env Env, deleteUser func(t *testing.T, userID string))

// RunSecondFactors checks an app.SecondFactors implementation.
func RunSecondFactors(t *testing.T, newStore SecondFactorStore) {
	t.Run("a secret is pending until it is confirmed", func(t *testing.T) { factorPendingThenConfirmed(t, newStore) })
	t.Run("a step is accepted once and never an older one", func(t *testing.T) { factorStepsOnlyForward(t, newStore) })
	t.Run("a recovery code works once, for its user", func(t *testing.T) { factorRecoveryCodes(t, newStore) })
	t.Run("removing takes secret and codes", func(t *testing.T) { factorRemove(t, newStore) })
	t.Run("nothing is kept for a user that is gone", func(t *testing.T) { factorFollowsUser(t, newStore) })
	t.Run("a secret is replaced only while it is the one named", func(t *testing.T) { factorReseal(t, newStore) })
}

func must(t *testing.T, ok bool, err error, what string) {
	t.Helper()
	if err != nil || !ok {
		t.Fatalf("%s = %v, %v; want true", what, ok, err)
	}
}

func mustNot(t *testing.T, ok bool, err error, what string) {
	t.Helper()
	if err != nil || ok {
		t.Fatalf("%s = %v, %v; want false", what, ok, err)
	}
}

func factorState(t *testing.T, f app.SecondFactors, userID string) (app.TOTPState, bool) {
	t.Helper()
	st, ok, err := f.Get(ctx, userID)
	if err != nil {
		t.Fatalf("Get(%s): %v", userID, err)
	}
	return st, ok
}

// enrolled returns a user with a confirmed secret, last step 100 and the
// recovery codes "h1" and "h2".
func enrolled(t *testing.T, f app.SecondFactors, env Env) string {
	t.Helper()
	u := env.NewUser(t)
	ok, err := f.Begin(ctx, u, "SECRET", t0)
	must(t, ok, err, "Begin")
	ok, err = f.Confirm(ctx, u, "SECRET", 100, []string{"h1", "h2"}, t0.Add(time.Minute))
	must(t, ok, err, "Confirm")
	return u
}

func factorPendingThenConfirmed(t *testing.T, newStore SecondFactorStore) {
	f, env, _ := newStore(t)
	alice, bob := env.NewUser(t), env.NewUser(t)
	if _, ok := factorState(t, f, alice); ok {
		t.Fatal("a new user has a second factor")
	}
	ok, err := f.Begin(ctx, alice, "FIRST", t0)
	must(t, ok, err, "Begin")
	ok, err = f.Begin(ctx, alice, "SECOND", t0) // starting again replaces the pending secret
	must(t, ok, err, "second Begin")
	ok, err = f.Begin(ctx, alice, "SECOND", t0.Add(time.Minute))
	must(t, ok, err, "third Begin")
	st, ok := factorState(t, f, alice)
	if !ok || st.Secret != "SECOND" || st.Confirmed || st.RecoveryCodes != 0 || !st.Since.Equal(t0.Add(time.Minute)) {
		t.Fatalf("pending state = %+v, %v", st, ok)
	}
	// A pending secret is not one to log in with.
	ok, err = f.UseStep(ctx, alice, 5)
	mustNot(t, ok, err, "UseStep on a pending secret")
	ok, err = f.ReplaceRecoveryCodes(ctx, alice, []string{"x"})
	mustNot(t, ok, err, "ReplaceRecoveryCodes on a pending secret")
	ok, err = f.UseRecoveryCode(ctx, alice, "x", t0)
	mustNot(t, ok, err, "UseRecoveryCode on a pending secret")

	ok, err = f.Confirm(ctx, alice, "FIRST", 7, []string{"h1"}, t0) // the replaced secret
	mustNot(t, ok, err, "Confirm of a replaced secret")
	ok, err = f.Confirm(ctx, bob, "SECOND", 7, []string{"h1"}, t0) // not bob's
	mustNot(t, ok, err, "Confirm for another user")
	at := t0.Add(time.Hour)
	ok, err = f.Confirm(ctx, alice, "SECOND", 7, []string{"h1", "h2", "h3"}, at)
	must(t, ok, err, "Confirm")
	st, _ = factorState(t, f, alice)
	if !st.Confirmed || !st.ConfirmedAt.Equal(at) || st.LastStep != 7 || st.RecoveryCodes != 3 || st.Secret != "SECOND" {
		t.Fatalf("confirmed state = %+v", st)
	}
	if _, ok := factorState(t, f, bob); ok {
		t.Error("bob got a second factor from alice's")
	}

	// Confirmed is final until it is removed.
	ok, err = f.Confirm(ctx, alice, "SECOND", 9, []string{"z"}, at)
	mustNot(t, ok, err, "second Confirm")
	ok, err = f.Begin(ctx, alice, "THIRD", at)
	mustNot(t, ok, err, "Begin over a confirmed secret")
	if st, _ := factorState(t, f, alice); st.Secret != "SECOND" || st.LastStep != 7 || st.RecoveryCodes != 3 {
		t.Errorf("state after refused calls = %+v", st)
	}
}

func factorStepsOnlyForward(t *testing.T, newStore SecondFactorStore) {
	f, env, _ := newStore(t)
	alice, bob := enrolled(t, f, env), enrolled(t, f, env)
	for _, step := range []int64{100, 99, 0, -1} { // 100 was used to confirm
		ok, err := f.UseStep(ctx, alice, step)
		mustNot(t, ok, err, "UseStep of a used or older step")
	}
	ok, err := f.UseStep(ctx, alice, 101)
	must(t, ok, err, "UseStep(101)")
	ok, err = f.UseStep(ctx, alice, 101)
	mustNot(t, ok, err, "UseStep(101) again")
	ok, err = f.UseStep(ctx, bob, 101) // each user has their own
	must(t, ok, err, "bob's UseStep(101)")
	ok, err = f.UseStep(ctx, "no-such-user", 500)
	mustNot(t, ok, err, "UseStep for nobody")

	// Of concurrent uses of one step, exactly one wins.
	const n = 8
	wins := make(chan bool, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			ok, err := f.UseStep(ctx, alice, 200)
			if err != nil {
				t.Error(err)
			}
			wins <- ok
		})
	}
	wg.Wait()
	close(wins)
	won := 0
	for ok := range wins {
		if ok {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d of %d concurrent uses of one step were accepted; want 1", won, n)
	}
}

func factorRecoveryCodes(t *testing.T, newStore SecondFactorStore) {
	f, env, _ := newStore(t)
	alice, bob := enrolled(t, f, env), env.NewUser(t)
	ok, err := f.UseRecoveryCode(ctx, bob, "h1", t0) // alice's code, bob's account
	mustNot(t, ok, err, "another user's recovery code")
	ok, err = f.UseRecoveryCode(ctx, alice, "nope", t0)
	mustNot(t, ok, err, "an unknown recovery code")
	ok, err = f.UseRecoveryCode(ctx, alice, "h1", t0)
	must(t, ok, err, "UseRecoveryCode")
	ok, err = f.UseRecoveryCode(ctx, alice, "h1", t0)
	mustNot(t, ok, err, "a used recovery code")
	if st, _ := factorState(t, f, alice); st.RecoveryCodes != 1 {
		t.Errorf("unused codes = %d; want 1", st.RecoveryCodes)
	}

	// Of concurrent uses of one code, exactly one wins.
	const n = 8
	wins := make(chan bool, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			ok, err := f.UseRecoveryCode(ctx, alice, "h2", t0)
			if err != nil {
				t.Error(err)
			}
			wins <- ok
		})
	}
	wg.Wait()
	close(wins)
	won := 0
	for ok := range wins {
		if ok {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d of %d concurrent uses of one recovery code were accepted; want 1", won, n)
	}

	// (A hash given twice is one code.)
	ok, err = f.ReplaceRecoveryCodes(ctx, alice, []string{"n1", "n2", "n3", "n3"})
	must(t, ok, err, "ReplaceRecoveryCodes")
	if st, _ := factorState(t, f, alice); st.RecoveryCodes != 3 || !st.Confirmed {
		t.Errorf("state after replacing = %+v", st)
	}
	ok, err = f.UseRecoveryCode(ctx, alice, "h1", t0)
	mustNot(t, ok, err, "a replaced recovery code")
	ok, err = f.UseRecoveryCode(ctx, alice, "n3", t0)
	must(t, ok, err, "a new recovery code")
	ok, err = f.ReplaceRecoveryCodes(ctx, bob, []string{"b1"})
	mustNot(t, ok, err, "ReplaceRecoveryCodes without a second factor")
	ok, err = f.UseRecoveryCode(ctx, bob, "b1", t0)
	mustNot(t, ok, err, "a code that was never stored")
}

func factorRemove(t *testing.T, newStore SecondFactorStore) {
	f, env, _ := newStore(t)
	alice, bob, carol := enrolled(t, f, env), enrolled(t, f, env), env.NewUser(t)
	ok, err := f.Begin(ctx, carol, "PENDING", t0)
	must(t, ok, err, "Begin")

	was, err := f.Remove(ctx, alice)
	must(t, was, err, "Remove of a confirmed secret")
	was, err = f.Remove(ctx, alice)
	mustNot(t, was, err, "Remove again")
	was, err = f.Remove(ctx, carol) // a pending one goes too, and is reported as such
	mustNot(t, was, err, "Remove of a pending secret")
	for _, u := range []string{alice, carol} {
		if _, ok := factorState(t, f, u); ok {
			t.Errorf("%s still has a state after Remove", u)
		}
	}
	ok, err = f.UseRecoveryCode(ctx, alice, "h1", t0)
	mustNot(t, ok, err, "a recovery code of a removed secret")
	ok, err = f.UseStep(ctx, alice, 999)
	mustNot(t, ok, err, "a step of a removed secret")
	if st, ok := factorState(t, f, bob); !ok || st.RecoveryCodes != 2 {
		t.Errorf("bob's state after alice's Remove = %+v, %v", st, ok)
	}

	// Abandon takes a pending secret and nothing else.
	dave := env.NewUser(t)
	ok, err = f.Begin(ctx, dave, "PENDING", t0)
	must(t, ok, err, "Begin")
	for _, u := range []string{dave, dave, bob, alice, "no-such-user"} {
		if err := f.Abandon(ctx, u); err != nil {
			t.Fatalf("Abandon(%s): %v", u, err)
		}
	}
	if _, ok := factorState(t, f, dave); ok {
		t.Error("a pending secret survived Abandon")
	}
	if st, ok := factorState(t, f, bob); !ok || !st.Confirmed || st.RecoveryCodes != 2 {
		t.Errorf("Abandon touched a confirmed secret: %+v, %v", st, ok)
	}

	// A fresh start: the codes of the earlier secret do not come back.
	ok, err = f.Begin(ctx, alice, "AGAIN", t0)
	must(t, ok, err, "Begin after Remove")
	ok, err = f.Confirm(ctx, alice, "AGAIN", 1, []string{"new"}, t0)
	must(t, ok, err, "Confirm after Remove")
	ok, err = f.UseRecoveryCode(ctx, alice, "h2", t0)
	mustNot(t, ok, err, "a recovery code of the earlier secret")
}

func factorFollowsUser(t *testing.T, newStore SecondFactorStore) {
	f, env, deleteUser := newStore(t)
	alice, bob := enrolled(t, f, env), enrolled(t, f, env)
	deleteUser(t, alice)
	if _, ok := factorState(t, f, alice); ok {
		t.Error("the second factor outlived its user")
	}
	ok, err := f.Begin(ctx, alice, "GHOST", t0)
	mustNot(t, ok, err, "Begin for a deleted user")
	ok, err = f.Begin(ctx, "no-such-user", "GHOST", t0)
	mustNot(t, ok, err, "Begin for a user that never was")
	ok, err = f.UseRecoveryCode(ctx, alice, "h1", t0)
	mustNot(t, ok, err, "a recovery code of a deleted user")
	if st, ok := factorState(t, f, bob); !ok || !st.Confirmed {
		t.Errorf("bob's state after alice was deleted = %+v, %v", st, ok)
	}
}

func factorReseal(t *testing.T, newStore SecondFactorStore) {
	f, env, _ := newStore(t)
	alice, bob := enrolled(t, f, env), enrolled(t, f, env)
	pending := env.NewUser(t)
	ok, err := f.Begin(ctx, pending, "PENDING", t0)
	must(t, ok, err, "Begin")

	ok, err = f.Reseal(ctx, alice, "NOT-IT", "OTHER")
	mustNot(t, ok, err, "Reseal(from another secret)")
	ok, err = f.Reseal(ctx, alice, "SECRET", "SECRET-2")
	must(t, ok, err, "Reseal(confirmed)")
	ok, err = f.Reseal(ctx, alice, "SECRET", "SECRET-3")
	mustNot(t, ok, err, "Reseal(from the secret that was replaced)")
	ok, err = f.Reseal(ctx, pending, "PENDING", "PENDING-2")
	must(t, ok, err, "Reseal(pending)")
	for _, id := range []string{"not-an-id", "00000000-0000-4000-8000-000000000000"} {
		ok, err = f.Reseal(ctx, id, "SECRET", "X")
		mustNot(t, ok, err, "Reseal(nobody)")
	}

	// Only the secret changed: alice is still confirmed, with her step and codes.
	st, _ := factorState(t, f, alice)
	if st.Secret != "SECRET-2" || !st.Confirmed || st.LastStep != 100 || st.RecoveryCodes != 2 {
		t.Errorf("alice after Reseal = %+v", st)
	}
	if st, _ := factorState(t, f, bob); st.Secret != "SECRET" {
		t.Errorf("bob's secret changed with alice's: %+v", st)
	}
	if st, _ := factorState(t, f, pending); st.Secret != "PENDING-2" || st.Confirmed {
		t.Errorf("the pending secret after Reseal = %+v", st)
	}
	// The pending secret is confirmed under its new value, not the old one.
	ok, err = f.Confirm(ctx, pending, "PENDING", 5, nil, t0)
	mustNot(t, ok, err, "Confirm(the replaced pending secret)")
	ok, err = f.Confirm(ctx, pending, "PENDING-2", 5, nil, t0)
	must(t, ok, err, "Confirm(the new pending secret)")
}
