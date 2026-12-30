package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/app"
)

func TestNormalizeLabel(t *testing.T) {
	for in, want := range map[string]string{
		"work":                   "work",
		"  Büro 2024\t":          "Büro 2024",
		"a b":                    "a b",
		strings.Repeat("a", 200): strings.Repeat("a", 200),
		"default":                "default",
	} {
		if got, err := app.NormalizeLabel(in); err != nil || got != want {
			t.Errorf("NormalizeLabel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for name, in := range map[string]string{
		"empty":                "",
		"only white space":     " \t\n",
		"too long":             strings.Repeat("a", 201),
		"too long in bytes":    strings.Repeat("ü", 101),
		"not UTF-8":            "a\xffb",
		"a NUL":                "a\x00b",
		"a line break":         "a\nb",
		"an escape":            "a\x1bb",
		"a C1 control":         "a\u0085b",
		"a zero-width space":   "a\u200bb",
		"a direction override": "a\u202eb",
		"a line separator":     "a\u2028b",
	} {
		if got, err := app.NormalizeLabel(in); !errors.Is(err, app.ErrBadLabel) || got != "" {
			t.Errorf("%s: NormalizeLabel(%q) = %q, %v; want ErrBadLabel", name, in, got, err)
		}
	}
}

func TestRenameConnection(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	svc := app.TimelineService{Events: store.Events, Accounts: store.Accounts}
	u, err := store.Users.Create(ctx, "a@x.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	main, _ := store.Accounts.Ensure(ctx, u.ID, "reddit", "main")
	if _, err := store.Accounts.Ensure(ctx, u.ID, "reddit", "alt"); err != nil {
		t.Fatal(err)
	}

	got, err := svc.RenameConnection(ctx, u.ID, main, "  work ")
	if err != nil || got.ID != main || got.Label != "work" || got.Source != "reddit" {
		t.Fatalf("RenameConnection = %+v, %v; want the connection as work", got, err)
	}
	for name, c := range map[string]struct {
		user, id, label string
		want            error
	}{
		"a bad label is refused before the store is asked": {u.ID, "nope", " ", app.ErrBadLabel},
		"no such connection":    {u.ID, "nope", "x", app.ErrNotFound},
		"another user's":        {"somebody", main, "x", app.ErrNotFound},
		"a label of the source": {u.ID, main, "alt", app.ErrLabelTaken},
	} {
		if got, err := svc.RenameConnection(ctx, c.user, c.id, c.label); !errors.Is(err, c.want) || got != (app.SourceAccount{}) {
			t.Errorf("%s: RenameConnection = %+v, %v; want %v", name, got, err, c.want)
		}
	}
	// A service without the port has no connections.
	if _, err := (app.TimelineService{Events: store.Events}).RenameConnection(ctx, u.ID, main, "x"); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("without Accounts: %v; want ErrNotFound", err)
	}
}
