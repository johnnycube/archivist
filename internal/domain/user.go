package domain

import (
	"strings"
	"time"
)

// User is an account holder (a tenant).
type User struct {
	ID           string
	Email        string
	PasswordHash string
	// EmailVerified records that an identity provider vouched for Email (a
	// login or link whose ID token said email_verified for this address).
	// Password signup proves nothing about the address, so it starts false.
	// Only a verified account may be found by email for an OIDC login: an
	// unverified one could have been registered by anyone under that address.
	EmailVerified bool
}

// Identity is an external login linked to a user: an identity provider's
// configured id and the subject it asserts for the person.
type Identity struct {
	Provider string
	Subject  string
	// Email is the address the provider reported when the link was made
	// ("" = none). It is a record, not the account's address.
	Email    string
	LinkedAt time.Time
}

// NormalizeEmail is THE identity rule for emails: surrounding whitespace is
// ignored and case does not matter, so "Me@Example.com " and "me@example.com"
// are the same user. Stores persist and look up the normalized form.
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// StoredEvent is an Event with storage identity and tenancy attached.
type StoredEvent struct {
	ID        string
	UserID    string
	AccountID string
	// ImportJobID is the import that last wrote this event ("" = none, e.g. seed).
	ImportJobID string
	IngestedAt  time.Time
	// Annotation is what the user added to the event. The timeline use
	// cases fill it in; an EventRepository leaves it empty.
	Annotation Annotation
	Event
}

// Annotation is what a user adds to one of their events: a favourite mark,
// a note and tags. The zero value is "nothing added".
type Annotation struct {
	Favourite bool
	Note      string
	// Tags are the user's labels, normalized (app.NormalizeTags): lower
	// case, no duplicates, sorted.
	Tags []string
	// UpdatedAt is when it was last changed (zero for none).
	UpdatedAt time.Time
}

// Empty reports whether there is nothing to store.
func (a Annotation) Empty() bool { return !a.Favourite && a.Note == "" && len(a.Tags) == 0 }
