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

// ErrNoAnnotationChange is a change that names no part.
var ErrNoAnnotationChange = errors.New("nothing to change: give favourite, note or tags")

// Annotate changes what the user added to one of their events and returns
// what the event has afterwards. favourite and note are changed
// independently: nil leaves that part as it is, so that marking an event
// never touches its note (and the other way round), whatever the caller
// last saw. A note is kept as written but for surrounding white space; ""
// removes it. ErrNotFound for an event the user does not have.
//
// Tags replace the event's tags as a set and are normalized first
// (NormalizeTags, ErrBadTags); an empty set removes them.
func (s TimelineService) Annotate(ctx context.Context, userID, eventID string, change AnnotationChange) (domain.Annotation, error) {
	if s.Annotations == nil {
		return domain.Annotation{}, ErrAnnotationsUnavailable
	}
	if change.Favourite == nil && change.Note == nil && change.Tags == nil {
		return domain.Annotation{}, ErrNoAnnotationChange
	}
	if change.Note != nil {
		text := strings.TrimSpace(*change.Note)
		if len(text) > MaxNoteBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return domain.Annotation{}, ErrBadNote
		}
		change.Note = &text
	}
	if change.Tags != nil {
		tags, err := NormalizeTags(*change.Tags)
		if err != nil {
			return domain.Annotation{}, err
		}
		change.Tags = &tags
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	a, ok, err := s.Annotations.Annotate(ctx, userID, eventID, change, clockOrNow(s.Clock).UTC())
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
