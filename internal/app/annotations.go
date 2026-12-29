package app

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/johnnycube/archivist/internal/domain"
)

// MaxNoteBytes bounds a note: a remark on an event, not a document.
const MaxNoteBytes = 4 << 10

// ErrBadNote is a note that is longer than MaxNoteBytes or is not text
// (invalid UTF-8, a NUL byte).
var ErrBadNote = errors.New("a note is at most 4096 bytes of text")

// ErrAnnotationsUnavailable means the store keeps no annotations
// (Deps.Annotations nil and Deps.Events is not one).
var ErrAnnotationsUnavailable = errors.New("annotations are not available on this server")

// Annotate sets what the user adds to one of their events — both parts at
// once: the caller sends the state it wants, not a change. A note is kept as
// written but for surrounding white space; nothing marked and no note
// removes the annotation. ErrNotFound for an event the user does not have.
func (s TimelineService) Annotate(ctx context.Context, userID, eventID string, favourite bool, note string) (domain.Annotation, error) {
	if s.Annotations == nil {
		return domain.Annotation{}, ErrAnnotationsUnavailable
	}
	note = strings.TrimSpace(note)
	if len(note) > MaxNoteBytes || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
		return domain.Annotation{}, ErrBadNote
	}
	a := domain.Annotation{Favourite: favourite, Note: note}
	if !a.Empty() {
		a.UpdatedAt = clockOrNow(s.Clock).UTC()
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	ok, err := s.Annotations.Annotate(ctx, userID, eventID, a)
	if err != nil {
		return domain.Annotation{}, timedOut(ctx, err)
	}
	if !ok {
		return domain.Annotation{}, ErrNotFound
	}
	return a, nil
}

// annotate fills in the annotations of evs, in place. The repository does
// not: what a user added is not part of what was imported.
func (s TimelineService) annotate(ctx context.Context, userID string, evs []*domain.StoredEvent) error {
	if s.Annotations == nil || len(evs) == 0 {
		return nil
	}
	ids := make([]string, len(evs))
	for i, ev := range evs {
		ids[i] = ev.ID
	}
	notes, err := s.Annotations.Annotations(ctx, userID, ids)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		ev.Annotation = notes[ev.ID]
	}
	return nil
}

// annotateEvents is annotate for a slice of events.
func (s TimelineService) annotateEvents(ctx context.Context, userID string, evs []domain.StoredEvent) error {
	ptrs := make([]*domain.StoredEvent, len(evs))
	for i := range evs {
		ptrs[i] = &evs[i]
	}
	return s.annotate(ctx, userID, ptrs)
}
