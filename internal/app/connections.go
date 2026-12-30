package app

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLabelBytes bounds a connection's label (a name like "work").
const MaxLabelBytes = 200

// ErrBadLabel is returned for a label a connection cannot be renamed to.
var ErrBadLabel = errors.New("a label is 1 to 200 bytes of text without control or invisible formatting characters")

// NormalizeLabel is the label a connection is renamed to: surrounding white
// space removed, then 1 to MaxLabelBytes bytes of valid UTF-8 without control
// characters, invisible formatting characters (a zero-width space, a
// direction override: two labels would look the same) or line and paragraph
// separators. An import's label is looser (it may be empty, which means
// "default"); what is typed for a rename is shown in lists and filters.
func NormalizeLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > MaxLabelBytes || !utf8.ValidString(label) {
		return "", ErrBadLabel
	}
	if strings.ContainsFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }) {
		return "", ErrBadLabel
	}
	return label, nil
}

// RenameConnection gives one of the user's connections another label and
// returns it as it is then. ErrBadLabel, ErrNotFound (no such connection of
// this user), ErrLabelTaken and ErrJobBusy (an import of the connection is
// queued or running) change nothing.
func (s TimelineService) RenameConnection(ctx context.Context, userID, accountID, label string) (SourceAccount, error) {
	label, err := NormalizeLabel(label)
	if err != nil {
		return SourceAccount{}, err
	}
	if s.Accounts == nil {
		return SourceAccount{}, ErrNotFound
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	ok, err := s.Accounts.Rename(ctx, userID, accountID, label)
	if err != nil {
		return SourceAccount{}, timedOut(ctx, err)
	}
	if !ok {
		return SourceAccount{}, ErrNotFound
	}
	list, err := s.Accounts.List(ctx, userID)
	if err != nil {
		return SourceAccount{}, timedOut(ctx, err)
	}
	for _, a := range list {
		if a.ID == accountID {
			return a, nil
		}
	}
	return SourceAccount{}, ErrNotFound // deleted with the account meanwhile
}
