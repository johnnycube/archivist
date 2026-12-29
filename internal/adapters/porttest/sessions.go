package porttest

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// RunSessions checks an app.Sessions implementation. factory returns a fresh,
// empty store whose sessions live for ttl and end after idle without use
// (0 = no idle timeout). The port deals in token HASHES only
// (the application layer generates and hashes tokens), so there is no clear
// token a store could leak; the suite uses arbitrary strings as hashes.
func RunSessions(t *testing.T, newStore func(t *testing.T, ttl, idle time.Duration) (app.Sessions, Env)) {
	t.Run("listing and ending a user's own sessions", func(t *testing.T) { runSessionManagement(t, newStore) })

	const ttl = time.Hour
	// The pre-idle-timeout contract holds unchanged for a store without one.
	factory := func(t *testing.T, ttl time.Duration) (app.Sessions, Env) { return newStore(t, ttl, 0) }

	lookup := func(t *testing.T, s app.Sessions, hash string, now time.Time) (string, bool) {
		t.Helper()
		uid, ok, err := s.Lookup(ctx, hash, now)
		if err != nil {
			t.Fatalf("Lookup(%q): %v", hash, err)
		}
		return uid, ok
	}

	t.Run("create and look up", func(t *testing.T) {
		s, env := factory(t, ttl)
		alice, bob := env.NewUser(t), env.NewUser(t)
		if err := s.Create(ctx, "hash-alice", alice, t0); err != nil {
			t.Fatal(err)
		}
		if err := s.Create(ctx, "hash-bob", bob, t0); err != nil {
			t.Fatal(err)
		}
		if uid, ok := lookup(t, s, "hash-alice", t0); !ok || uid != alice {
			t.Errorf("Lookup(alice's) = %q,%v; want %q,true", uid, ok, alice)
		}
		if uid, ok := lookup(t, s, "hash-bob", t0); !ok || uid != bob {
			t.Errorf("Lookup(bob's) = %q,%v; want %q,true", uid, ok, bob)
		}
		if _, ok := lookup(t, s, "hash-nobody", t0); ok {
			t.Error("an unknown hash resolved to a session")
		}
		if _, ok := lookup(t, s, "", t0); ok {
			t.Error("the empty hash resolved to a session")
		}
	})

	t.Run("AuthenticatedAt is the authAt the session was created with, while it is live", func(t *testing.T) {
		s, env := newStore(t, ttl, 30*time.Minute)
		alice, bob := env.NewUser(t), env.NewUser(t)
		if err := s.Create(ctx, "hash-alice", alice, t0); err != nil {
			t.Fatal(err)
		}
		// bob proved who he is an hour before this session began.
		bobAuth := t0.Add(-time.Hour)
		if err := s.CreateReplacing(ctx, "hash-bob", bob, "", t0.Add(time.Minute), bobAuth); err != nil {
			t.Fatal(err)
		}
		// Unknown stays unknown: the zero time, not the creation time.
		if err := s.CreateReplacing(ctx, "hash-unknown", alice, "", t0, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if uid, at, ok, err := s.AuthenticatedAt(ctx, "hash-unknown", t0); err != nil || !ok || uid != alice || !at.IsZero() {
			t.Errorf("AuthenticatedAt(unknown authAt) = %q,%v,%v,%v; want %q, the zero time, true, nil", uid, at, ok, err, alice)
		}
		uid, started, ok, err := s.AuthenticatedAt(ctx, "hash-alice", t0.Add(10*time.Minute))
		if err != nil || !ok || uid != alice || !started.Equal(t0) {
			t.Errorf("AuthenticatedAt(alice's) = %q,%v,%v,%v; want %q,%v,true,nil", uid, started, ok, err, alice, t0)
		}
		uid, started, ok, err = s.AuthenticatedAt(ctx, "hash-bob", t0.Add(10*time.Minute))
		if err != nil || !ok || uid != bob || !started.Equal(bobAuth) {
			t.Errorf("AuthenticatedAt(bob's) = %q,%v,%v,%v; want %q,%v,true,nil", uid, started, ok, err, bob, bobAuth)
		}
		// Use does not move it.
		if _, ok := lookup(t, s, "hash-alice", t0.Add(20*time.Minute)); !ok {
			t.Fatal("alice's session ended early")
		}
		if _, started, ok, _ := s.AuthenticatedAt(ctx, "hash-alice", t0.Add(21*time.Minute)); !ok || !started.Equal(t0) {
			t.Errorf("AuthenticatedAt after use = %v,%v; want %v,true", started, ok, t0)
		}
		// AuthenticatedAt is not use: bob's session, never looked up, idles out.
		if _, _, ok, _ := s.AuthenticatedAt(ctx, "hash-bob", t0.Add(25*time.Minute)); !ok {
			t.Fatal("bob's session ended before its idle timeout")
		}
		if _, _, ok, err := s.AuthenticatedAt(ctx, "hash-bob", t0.Add(32*time.Minute)); ok || err != nil {
			t.Errorf("AuthenticatedAt of an idle session = %v,%v; want false,nil", ok, err)
		}
		if _, ok := lookup(t, s, "hash-bob", t0.Add(32*time.Minute)); ok {
			t.Error("AuthenticatedAt kept an idle session alive")
		}
		// Dead for Lookup, dead for AuthenticatedAt.
		for _, hash := range []string{"hash-nobody", ""} {
			if _, _, ok, err := s.AuthenticatedAt(ctx, hash, t0); ok || err != nil {
				t.Errorf("AuthenticatedAt(%q) = %v,%v; want false,nil", hash, ok, err)
			}
		}
		if _, _, ok, err := s.AuthenticatedAt(ctx, "hash-alice", t0.Add(ttl)); ok || err != nil {
			t.Errorf("AuthenticatedAt of an expired session = %v,%v; want false,nil", ok, err)
		}
		if err := s.Revoke(ctx, "hash-alice"); err != nil {
			t.Fatal(err)
		}
		if _, _, ok, _ := s.AuthenticatedAt(ctx, "hash-alice", t0.Add(22*time.Minute)); ok {
			t.Error("AuthenticatedAt of a revoked session reported it live")
		}
	})

	t.Run("a pending link is taken once, by its session, user and state, in time", func(t *testing.T) {
		s, env := newStore(t, ttl, 30*time.Minute)
		alice, bob := env.NewUser(t), env.NewUser(t)
		for hash, user := range map[string]string{"alice-1": alice, "alice-2": alice, "bob-1": bob} {
			if err := s.Create(ctx, hash, user, t0); err != nil {
				t.Fatal(err)
			}
		}
		set := func(hash, user, state string, now, expires time.Time) bool {
			t.Helper()
			ok, err := s.SetPendingLink(ctx, hash, user, state, now, expires)
			if err != nil {
				t.Fatalf("SetPendingLink(%q, %q): %v", hash, state, err)
			}
			return ok
		}
		take := func(hash, user, state string, now time.Time) bool {
			t.Helper()
			ok, err := s.TakePendingLink(ctx, hash, user, state, now)
			if err != nil {
				t.Fatalf("TakePendingLink(%q, %q): %v", hash, state, err)
			}
			return ok
		}
		until := t0.Add(10 * time.Minute)

		// Nothing pending: nothing to take, whatever the state.
		for _, state := range []string{"state-a", ""} {
			if take("alice-1", alice, state, t0) {
				t.Errorf("took %q from a session without a pending link", state)
			}
		}
		// Only a live session of that user gets one.
		if set("alice-1", bob, "state-x", t0, until) || set("nobody", alice, "state-x", t0, until) {
			t.Error("SetPendingLink accepted a session that is not the user's")
		}
		for _, id := range []string{unknownID, malformedID, ""} {
			if set("alice-1", id, "state-x", t0, until) || take("alice-1", id, "state-x", t0) {
				t.Errorf("user %q set or took a pending link on alice's session", id)
			}
		}
		if take("alice-1", alice, "state-x", t0) {
			t.Fatal("a refused SetPendingLink left a pending link")
		}

		if !set("alice-1", alice, "state-a", t0, until) {
			t.Fatal("SetPendingLink on the user's live session = false")
		}
		// Every mismatch is refused and leaves the pending link in place.
		for name, try := range map[string]func() bool{
			"another state":                  func() bool { return take("alice-1", alice, "state-b", t0) },
			"the empty state":                func() bool { return take("alice-1", alice, "", t0) },
			"another session of the user":    func() bool { return take("alice-2", alice, "state-a", t0) },
			"another user's session":         func() bool { return take("bob-1", bob, "state-a", t0) },
			"another user on this session":   func() bool { return take("alice-1", bob, "state-a", t0) },
			"an unknown session":             func() bool { return take("nobody", alice, "state-a", t0) },
			"at its expiry":                  func() bool { return take("alice-1", alice, "state-a", until) },
			"after its expiry":               func() bool { return take("alice-1", alice, "state-a", until.Add(time.Minute)) },
			"after the session's idle limit": func() bool { return take("alice-1", alice, "state-a", t0.Add(31*time.Minute)) },
		} {
			if try() {
				t.Errorf("TakePendingLink with %s = true", name)
			}
		}
		if !take("alice-1", alice, "state-a", until.Add(-time.Second)) {
			t.Fatal("the pending link was not there after the refused attempts")
		}
		if take("alice-1", alice, "state-a", until.Add(-time.Second)) {
			t.Error("a pending link was taken twice")
		}
		// It does not disturb the session.
		if uid, ok := lookup(t, s, "alice-1", t0.Add(time.Minute)); !ok || uid != alice {
			t.Error("taking the pending link ended the session")
		}

		// A newer one replaces the older.
		if !set("alice-1", alice, "state-c", t0, until) || !set("alice-1", alice, "state-d", t0, until) {
			t.Fatal("SetPendingLink = false")
		}
		if take("alice-1", alice, "state-c", t0) {
			t.Error("a replaced pending link was taken")
		}
		if !take("alice-1", alice, "state-d", t0) {
			t.Error("the newer pending link was not there")
		}

		// It goes with the session.
		if !set("alice-2", alice, "state-e", t0, until) {
			t.Fatal("SetPendingLink = false")
		}
		if err := s.Revoke(ctx, "alice-2"); err != nil {
			t.Fatal(err)
		}
		if take("alice-2", alice, "state-e", t0) {
			t.Error("a revoked session's pending link was taken")
		}
		// A dead session gets none.
		if set("bob-1", bob, "state-f", t0.Add(ttl), t0.Add(2*ttl)) {
			t.Error("SetPendingLink accepted an expired session")
		}
	})

	t.Run("concurrent TakePendingLink: exactly one wins", func(t *testing.T) {
		s, env := newStore(t, ttl, 0)
		u := env.NewUser(t)
		if err := s.Create(ctx, "h", u, t0); err != nil {
			t.Fatal(err)
		}
		for round := range 10 {
			state := fmt.Sprintf("state-%d", round)
			if ok, err := s.SetPendingLink(ctx, "h", u, state, t0, t0.Add(time.Minute)); err != nil || !ok {
				t.Fatalf("SetPendingLink = %v, %v", ok, err)
			}
			var wg sync.WaitGroup
			var won atomic.Int32
			for range 8 {
				wg.Go(func() {
					if ok, err := s.TakePendingLink(ctx, "h", u, state, t0); err == nil && ok {
						won.Add(1)
					}
				})
			}
			wg.Wait()
			if won.Load() != 1 {
				t.Fatalf("round %d: %d callers took the pending link; want exactly 1", round, won.Load())
			}
		}
	})

	t.Run("sessions expire after the TTL, by the caller's clock", func(t *testing.T) {
		s, env := factory(t, ttl)
		u := env.NewUser(t)
		if err := s.Create(ctx, "h", u, t0); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			at   time.Duration
			want bool
		}{
			{0, true}, {ttl - time.Second, true}, {ttl, false}, {ttl + time.Second, false}, {100 * ttl, false},
		} {
			if _, ok := lookup(t, s, "h", t0.Add(tc.at)); ok != tc.want {
				t.Errorf("Lookup at +%v = %v, want %v", tc.at, ok, tc.want)
			}
		}
	})

	t.Run("creating a session never disturbs live ones", func(t *testing.T) {
		s, env := factory(t, ttl)
		u := env.NewUser(t)
		_ = s.Create(ctx, "old", u, t0)
		_ = s.Create(ctx, "mid", u, t0.Add(ttl/2))
		later := t0.Add(ttl + time.Minute) // "old" has expired, "mid" has not
		if err := s.Create(ctx, "new", u, later); err != nil {
			t.Fatal(err)
		}
		for hash, want := range map[string]bool{"old": false, "mid": true, "new": true} {
			if _, ok := lookup(t, s, hash, later); ok != want {
				t.Errorf("Lookup(%q) after a later Create = %v, want %v", hash, ok, want)
			}
		}
	})

	t.Run("Revoke ends exactly one session", func(t *testing.T) {
		s, env := factory(t, ttl)
		u := env.NewUser(t)
		_ = s.Create(ctx, "h1", u, t0)
		_ = s.Create(ctx, "h2", u, t0)
		if err := s.Revoke(ctx, "h1"); err != nil {
			t.Fatal(err)
		}
		if _, ok := lookup(t, s, "h1", t0); ok {
			t.Error("revoked session still resolves")
		}
		if _, ok := lookup(t, s, "h2", t0); !ok {
			t.Error("Revoke ended another session of the user")
		}
		if err := s.Revoke(ctx, "h1"); err != nil {
			t.Errorf("revoking twice = %v, want a no-op", err)
		}
		if err := s.Revoke(ctx, "never-existed"); err != nil {
			t.Errorf("revoking an unknown hash = %v, want a no-op", err)
		}
	})

	t.Run("RevokeUser ends all of that user's sessions and nobody else's", func(t *testing.T) {
		s, env := factory(t, ttl)
		alice, bob := env.NewUser(t), env.NewUser(t)
		_ = s.Create(ctx, "a1", alice, t0)
		_ = s.Create(ctx, "a2", alice, t0)
		_ = s.Create(ctx, "b1", bob, t0)
		if err := s.RevokeUser(ctx, alice); err != nil {
			t.Fatal(err)
		}
		for _, h := range []string{"a1", "a2"} {
			if _, ok := lookup(t, s, h, t0); ok {
				t.Errorf("RevokeUser left session %q alive", h)
			}
		}
		if uid, ok := lookup(t, s, "b1", t0); !ok || uid != bob {
			t.Error("RevokeUser(alice) ended bob's session")
		}
		if err := s.RevokeUser(ctx, alice); err != nil {
			t.Errorf("RevokeUser without sessions = %v, want a no-op", err)
		}
	})

	t.Run("idle sessions end before their TTL; used ones do not", func(t *testing.T) {
		const ttl, idle = 30 * 24 * time.Hour, 24 * time.Hour
		// (A factory call empties the store, so each store is used up before
		// the next one is made.)
		for _, tc := range []struct {
			at   time.Duration
			want bool
		}{{idle - time.Second, true}, {idle, false}, {idle + time.Hour, false}} {
			s2, env2 := newStore(t, ttl, idle)
			_ = s2.Create(ctx, "h", env2.NewUser(t), t0)
			if _, ok := lookup(t, s2, "h", t0.Add(tc.at)); ok != tc.want {
				t.Errorf("first Lookup at +%v = %v, want %v", tc.at, ok, tc.want)
			}
		}
		s, env := newStore(t, ttl, idle)
		u := env.NewUser(t)
		_ = s.Create(ctx, "used", u, t0)
		_ = s.Create(ctx, "unused", u, t0)
		// "used" is looked up every 20h for 5 days: never idle for 24h.
		for at := 20 * time.Hour; at <= 120*time.Hour; at += 20 * time.Hour {
			if _, ok := lookup(t, s, "used", t0.Add(at)); !ok {
				t.Fatalf("a session used every 20h ended at +%v (idle timeout %v)", at, idle)
			}
		}
		if _, ok := lookup(t, s, "unused", t0.Add(120*time.Hour)); ok {
			t.Error("a session unused for 5 days survived a 24h idle timeout")
		}
		// An idle-expired session stays dead: looking at it must not revive it.
		if _, ok := lookup(t, s, "unused", t0.Add(120*time.Hour+time.Second)); ok {
			t.Error("an idle-expired session came back")
		}
		// Use does not extend the absolute TTL.
		if _, ok := lookup(t, s, "used", t0.Add(120*time.Hour+idle-time.Second)); !ok {
			t.Error("session ended less than the idle timeout after its last use")
		}
		s3, env3 := newStore(t, 2*time.Hour, time.Hour)
		_ = s3.Create(ctx, "h", env3.NewUser(t), t0)
		for at := 30 * time.Minute; at < 2*time.Hour; at += 30 * time.Minute {
			if _, ok := lookup(t, s3, "h", t0.Add(at)); !ok {
				t.Fatalf("in-use session ended at +%v", at)
			}
		}
		if _, ok := lookup(t, s3, "h", t0.Add(2*time.Hour)); ok {
			t.Error("a session in constant use outlived its absolute TTL")
		}
	})

	// Use is recorded at most once per SessionTouchInterval. Observable: a
	// Lookup sooner than that after the recorded use does not count as use.
	t.Run("use is recorded once per touch interval, not per Lookup", func(t *testing.T) {
		const idle = time.Hour
		touch := app.SessionTouchInterval
		s, env := newStore(t, 24*time.Hour, idle)
		u := env.NewUser(t)
		_ = s.Create(ctx, "h", u, t0)
		if _, ok := lookup(t, s, "h", t0.Add(touch-time.Second)); !ok { // not recorded: too soon
			t.Fatal("fresh session not found")
		}
		if _, ok := lookup(t, s, "h", t0.Add(idle)); ok {
			t.Errorf("a Lookup %v after creation was recorded as use (the session outlived created+idle)", touch-time.Second)
		}
		_ = s.Create(ctx, "h2", u, t0)
		if _, ok := lookup(t, s, "h2", t0.Add(touch)); !ok { // recorded
			t.Fatal("fresh session not found")
		}
		if _, ok := lookup(t, s, "h2", t0.Add(idle)); !ok {
			t.Errorf("a Lookup %v after creation was not recorded as use", touch)
		}
		_ = s.Create(ctx, "h3", u, t0)
		lookup(t, s, "h3", t0.Add(touch)) // recorded
		if _, ok := lookup(t, s, "h3", t0.Add(touch+idle)); ok {
			t.Error("session alive a full idle timeout after its last recorded use")
		}
	})

	t.Run("CreateReplacing revokes the user's previous session, and only that", func(t *testing.T) {
		s, env := factory(t, ttl)
		alice, bob := env.NewUser(t), env.NewUser(t)
		_ = s.Create(ctx, "alice-old", alice, t0)
		_ = s.Create(ctx, "alice-other-device", alice, t0)
		_ = s.Create(ctx, "bob-1", bob, t0)
		if err := s.CreateReplacing(ctx, "alice-new", alice, "alice-old", t0, t0); err != nil {
			t.Fatal(err)
		}
		for hash, want := range map[string]bool{"alice-new": true, "alice-old": false, "alice-other-device": true, "bob-1": true} {
			if _, ok := lookup(t, s, hash, t0); ok != want {
				t.Errorf("after replacing alice-old: Lookup(%q) = %v, want %v", hash, ok, want)
			}
		}
		// Somebody else's session is not alice's to revoke; nor is an unknown
		// or empty hash an error.
		for _, previous := range []string{"bob-1", "never-existed", ""} {
			hash := "alice-after-" + previous
			if err := s.CreateReplacing(ctx, hash, alice, previous, t0, t0); err != nil {
				t.Fatalf("CreateReplacing(previous %q): %v", previous, err)
			}
			if uid, ok := lookup(t, s, hash, t0); !ok || uid != alice {
				t.Errorf("CreateReplacing(previous %q) created no session", previous)
			}
		}
		if uid, ok := lookup(t, s, "bob-1", t0); !ok || uid != bob {
			t.Error("alice's login revoked bob's session")
		}
		// The new session expires like any other.
		if _, ok := lookup(t, s, "alice-new", t0.Add(ttl)); ok {
			t.Error("a session made by CreateReplacing outlived the TTL")
		}
	})
}

// listHashes is List reduced to the token hashes, in the order returned.
func listHashes(t *testing.T, s app.Sessions, userID string, now time.Time) []string {
	t.Helper()
	infos, err := s.List(ctx, userID, now)
	if err != nil {
		t.Fatalf("List(%s): %v", userID, err)
	}
	out := make([]string, 0, len(infos))
	for _, i := range infos {
		out = append(out, i.TokenHash)
	}
	return out
}

func createSession(t *testing.T, s app.Sessions, hash, userID string, now time.Time) {
	t.Helper()
	if err := s.Create(ctx, hash, userID, now); err != nil {
		t.Fatalf("Create(%s): %v", hash, err)
	}
}

func wantHashes(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s = %v; want %v", what, got, want)
	}
}

// sessionStore is RunSessions' factory.
type sessionStore = func(t *testing.T, ttl, idle time.Duration) (app.Sessions, Env)

// runSessionManagement checks List, SetClient, RevokeOwned and RevokeOthers.
func runSessionManagement(t *testing.T, newStore sessionStore) {
	t.Run("List is the user's live sessions, most recently used first", func(t *testing.T) { sessionsAreListed(t, newStore) })
	t.Run("SetClient labels one session", func(t *testing.T) { sessionIsLabelled(t, newStore) })
	t.Run("RevokeOwned ends only a session of that user", func(t *testing.T) { sessionIsRevokedByOwner(t, newStore) })
	t.Run("RevokeOthers keeps one session and other users' sessions", func(t *testing.T) { otherSessionsAreRevoked(t, newStore) })
}

func sessionsAreListed(t *testing.T, newStore sessionStore) {
	s, env := newStore(t, 10*time.Hour, 2*time.Hour)
	alice, bob := env.NewUser(t), env.NewUser(t)
	createSession(t, s, "a-old", alice, t0)
	createSession(t, s, "a-new", alice, t0.Add(time.Minute))
	createSession(t, s, "b-1", bob, t0)
	wantHashes(t, "alice's sessions", listHashes(t, s, alice, t0.Add(2*time.Minute)), "a-new", "a-old")
	wantHashes(t, "bob's sessions", listHashes(t, s, bob, t0.Add(2*time.Minute)), "b-1")
	wantHashes(t, "an unknown user's sessions", listHashes(t, s, "no-such-user", t0))

	// A use moves a session to the front; List itself is not a use.
	used := t0.Add(time.Hour)
	if _, ok, err := s.Lookup(ctx, "a-old", used); err != nil || !ok {
		t.Fatalf("Lookup = %v, %v", ok, err)
	}
	infos, err := s.List(ctx, alice, used)
	if err != nil || len(infos) != 2 {
		t.Fatalf("List = %+v, %v", infos, err)
	}
	if infos[0].TokenHash != "a-old" || !infos[0].LastSeenAt.Equal(used) || !infos[0].CreatedAt.Equal(t0) {
		t.Errorf("first = %+v; want a-old, created %v, last seen %v", infos[0], t0, used)
	}
	// a-new idles out two hours after its creation, however often it is listed.
	wantHashes(t, "after a-new idled out", listHashes(t, s, alice, t0.Add(2*time.Hour+time.Minute)), "a-old")
	// ...and everything ends at the absolute expiry.
	wantHashes(t, "after expiry", listHashes(t, s, alice, t0.Add(11*time.Hour)))
}

func sessionIsLabelled(t *testing.T, newStore sessionStore) {
	s, env := newStore(t, time.Hour, 0)
	alice := env.NewUser(t)
	createSession(t, s, "a-1", alice, t0)
	createSession(t, s, "a-2", alice, t0.Add(time.Second))
	if err := s.SetClient(ctx, "a-1", "Firefox on Linux"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetClient(ctx, "no-such-session", "x"); err != nil {
		t.Errorf("SetClient on an unknown hash: %v; want a no-op", err)
	}
	infos, err := s.List(ctx, alice, t0.Add(time.Minute))
	if err != nil || len(infos) != 2 {
		t.Fatalf("List = %+v, %v", infos, err)
	}
	if infos[0].TokenHash != "a-2" || infos[0].Client != "" || infos[1].Client != "Firefox on Linux" {
		t.Errorf("labels = %+v", infos)
	}
}

func sessionIsRevokedByOwner(t *testing.T, newStore sessionStore) {
	s, env := newStore(t, time.Hour, 0)
	alice, bob := env.NewUser(t), env.NewUser(t)
	createSession(t, s, "a-1", alice, t0)
	createSession(t, s, "b-1", bob, t0)
	for _, c := range []struct{ user, hash string }{{alice, "b-1"}, {alice, "no-such"}, {"no-such-user", "a-1"}} {
		if ok, err := s.RevokeOwned(ctx, c.user, c.hash); err != nil || ok {
			t.Errorf("RevokeOwned(%s, %s) = %v, %v; want false", c.user, c.hash, ok, err)
		}
	}
	wantHashes(t, "bob's sessions", listHashes(t, s, bob, t0), "b-1")
	if ok, err := s.RevokeOwned(ctx, alice, "a-1"); err != nil || !ok {
		t.Errorf("RevokeOwned(own) = %v, %v; want true", ok, err)
	}
	if _, ok, _ := s.Lookup(ctx, "a-1", t0); ok {
		t.Error("the revoked session is still live")
	}
	if ok, _ := s.RevokeOwned(ctx, alice, "a-1"); ok {
		t.Error("a second RevokeOwned reported a removal")
	}
}

func otherSessionsAreRevoked(t *testing.T, newStore sessionStore) {
	s, env := newStore(t, time.Hour, 0)
	alice, bob := env.NewUser(t), env.NewUser(t)
	for _, h := range []string{"a-1", "a-2", "a-3"} {
		createSession(t, s, h, alice, t0)
	}
	createSession(t, s, "b-1", bob, t0)
	// A kept hash that is not a session of the user revokes nothing: not
	// somebody else's, not one that is gone.
	for _, keep := range []string{"a-1", "no-such", ""} {
		if n, err := s.RevokeOthers(ctx, bob, keep); err != nil || n != 0 {
			t.Errorf("RevokeOthers(bob, keep %q) = %d, %v; want 0", keep, n, err)
		}
	}
	wantHashes(t, "bob's sessions", listHashes(t, s, bob, t0), "b-1")
	wantHashes(t, "alice's sessions", listHashes(t, s, alice, t0), "a-1", "a-2", "a-3")
	if n, err := s.RevokeOthers(ctx, alice, "a-2"); err != nil || n != 2 {
		t.Errorf("RevokeOthers = %d, %v; want 2", n, err)
	}
	wantHashes(t, "alice's sessions afterwards", listHashes(t, s, alice, t0), "a-2")
	if n, err := s.RevokeOthers(ctx, alice, "a-2"); err != nil || n != 0 {
		t.Errorf("a second RevokeOthers = %d, %v; want 0", n, err)
	}
}
