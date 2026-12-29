package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

// brokenAudit is an audit log that cannot be written.
type brokenAudit struct{ app.AuditLog }

func (brokenAudit) Record(context.Context, app.AuditEntry) error {
	return errors.New("connection lost")
}

// The audit log describes what happened; it never decides whether it did.
func TestAnAuditLogThatFailsDoesNotFailTheAction(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}, Audit: brokenAudit{store.Audit}})
	me, token, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil || token == "" {
		t.Fatalf("SignUp = %v", err)
	}
	if _, _, err := a.Auth.LogInGuarded(ctx, "me@example.com", "password123", "", ""); err != nil {
		t.Errorf("LogInGuarded = %v", err)
	}
	if _, err := a.Auth.ChangePassword(ctx, me.ID, app.Confirmation{Password: "password123"}, "another-password-1"); err != nil {
		t.Errorf("ChangePassword = %v", err)
	}
}

// The operator's changes are in the owner's log too, without an address.
func TestOperatorChangesAreInTheOwnersLog(t *testing.T) {
	ctx := app.WithClient(context.Background(), app.Client{}) // the CLI: no request
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	a := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}, Audit: store.Audit})
	me, _, err := a.Auth.SignUp(ctx, "me@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Admin.ResetPassword(ctx, "me@example.com", "another-password-1"); err != nil {
		t.Fatal(err)
	}
	got, err := a.Auth.Activity(ctx, me.ID)
	if err != nil || len(got) != 2 || got[0].Action != app.AuditPasswordReset || got[0].IP != "" {
		t.Fatalf("activity = %+v, %v; want the reset first, without an address", got, err)
	}
	// Without an audit log there is no activity, and nothing breaks.
	bare := app.New(app.Deps{Users: store.Users, Sessions: store.Sessions, Hasher: cryptoHasher{}})
	if got, err := bare.Auth.Activity(ctx, me.ID); err != nil || len(got) != 0 {
		t.Errorf("activity without a log = %+v, %v", got, err)
	}
}
