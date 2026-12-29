package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

func sessionsApp(t *testing.T) *app.App {
	t.Helper()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	return app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}})
}

func TestAUserSeesAndEndsOnlyTheirOwnSessions(t *testing.T) {
	ctx := context.Background()
	a := sessionsApp(t)
	me, laptop, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	_, phone, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "")
	if err != nil {
		t.Fatal(err)
	}
	other, theirs, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Auth.LabelSession(ctx, phone, "Phone"); err != nil {
		t.Fatal(err)
	}

	mine, err := a.Auth.ListSessions(ctx, me.ID, laptop)
	if err != nil || len(mine) != 2 {
		t.Fatalf("ListSessions = %+v, %v; want two", mine, err)
	}
	var phoneID string
	for _, s := range mine {
		if s.ID == "" || strings.Contains(laptop+phone, s.ID) {
			t.Errorf("session id %q is empty or part of a token", s.ID)
		}
		if s.Current == (s.Client == "Phone") {
			t.Errorf("session %+v: the laptop asks, the phone is labelled", s)
		}
		if !s.Current {
			phoneID = s.ID
		}
	}
	theirSessions, err := a.Auth.ListSessions(ctx, other.ID, theirs)
	if err != nil || len(theirSessions) != 1 {
		t.Fatalf("the other user's sessions = %+v, %v", theirSessions, err)
	}

	// Another user's session id is not found, and nothing happens to it.
	if _, err := a.Auth.RevokeSession(ctx, me.ID, theirSessions[0].ID, laptop); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("revoking another user's session = %v; want ErrNotFound", err)
	}
	if _, err := a.Auth.RevokeSession(ctx, other.ID, phoneID, theirs); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("the other user revoking mine = %v; want ErrNotFound", err)
	}
	for name, token := range map[string]string{"theirs": theirs, "phone": phone, "laptop": laptop} {
		if _, ok, _ := a.Auth.Authenticate(ctx, token); !ok {
			t.Fatalf("%s session ended by a refused revocation", name)
		}
	}

	if current, err := a.Auth.RevokeSession(ctx, me.ID, phoneID, laptop); err != nil || current {
		t.Fatalf("revoking the phone from the laptop = current %v, %v", current, err)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, phone); ok {
		t.Error("the revoked session still authenticates")
	}
	if _, err := a.Auth.RevokeSession(ctx, me.ID, phoneID, laptop); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("revoking it again = %v; want ErrNotFound", err)
	}
	// Ending the session that asks is a logout, and says so.
	laptopID := mine[0].ID
	if !mine[0].Current {
		laptopID = mine[1].ID
	}
	if current, err := a.Auth.RevokeSession(ctx, me.ID, laptopID, laptop); err != nil || !current {
		t.Errorf("revoking the asking session = current %v, %v; want true", current, err)
	}
	if _, ok, _ := a.Auth.Authenticate(ctx, laptop); ok {
		t.Error("the asking session survived its own revocation")
	}
}

func TestRevokeOtherSessionsKeepsTheOneThatAsks(t *testing.T) {
	ctx := context.Background()
	a := sessionsApp(t)
	me, first, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	var others []string
	for range 3 {
		_, token, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", "")
		if err != nil {
			t.Fatal(err)
		}
		others = append(others, token)
	}
	_, theirs, err := a.Auth.SignUp(ctx, "other@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auth.RevokeOtherSessions(ctx, me.ID, ""); err == nil {
		t.Error("revoking the others without a session of one's own succeeded")
	}
	n, err := a.Auth.RevokeOtherSessions(ctx, me.ID, first)
	if err != nil || n != 3 {
		t.Fatalf("RevokeOtherSessions = %d, %v; want 3", n, err)
	}
	for _, token := range others {
		if _, ok, _ := a.Auth.Authenticate(ctx, token); ok {
			t.Error("another session of mine survived")
		}
	}
	for name, token := range map[string]string{"mine": first, "theirs": theirs} {
		if _, ok, _ := a.Auth.Authenticate(ctx, token); !ok {
			t.Errorf("%s session was ended", name)
		}
	}
}

// The label is the client's text: control characters and invalid UTF-8 go,
// and it is cut to the port's bound at a character boundary.
func TestSessionLabelIsCleanedAndBounded(t *testing.T) {
	ctx := context.Background()
	a := sessionsApp(t)
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	label := func() string {
		t.Helper()
		got, err := a.Auth.ListSessions(ctx, me.ID, token)
		if err != nil || len(got) != 1 {
			t.Fatalf("ListSessions = %+v, %v", got, err)
		}
		return got[0].Client
	}
	if err := a.Auth.LabelSession(ctx, token, "  Fire\x00fox\r\n\x1b[31m \xff/1.0\u202e "); err != nil {
		t.Fatal(err)
	}
	if got := label(); got != "Firefox[31m /1.0" {
		t.Errorf("label = %q", got)
	}
	if err := a.Auth.LabelSession(ctx, token, strings.Repeat("é", 500)); err != nil {
		t.Fatal(err)
	}
	if got := label(); len(got) != app.SessionClientMax || !utf8.ValidString(got) {
		t.Errorf("long label: %d bytes, valid UTF-8 %v; want %d", len(got), utf8.ValidString(got), app.SessionClientMax)
	}
	// Nothing to say leaves the label alone, and no token is no session.
	if err := a.Auth.LabelSession(ctx, token, "\x00\n"); err != nil {
		t.Fatal(err)
	}
	if err := a.Auth.LabelSession(ctx, "", "Firefox"); err != nil {
		t.Fatal(err)
	}
	if got := label(); len(got) != app.SessionClientMax {
		t.Errorf("an empty label replaced the old one: %q", got)
	}
}
