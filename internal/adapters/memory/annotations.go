package memory

import (
	"context"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

var _ app.Annotations = (*Events)(nil)

// Annotate merges change into the event's annotation; an annotation with
// nothing left is removed.
func (m *Events) Annotate(_ context.Context, userID, eventID string, change app.AnnotationChange, now time.Time) (domain.Annotation, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byUser[userID][eventID]; !ok {
		return domain.Annotation{}, false, nil
	}
	a := m.notes[eventID]
	if change.Favourite != nil {
		a.Favourite = *change.Favourite
	}
	if change.Note != nil {
		a.Note = *change.Note
	}
	if a.Empty() {
		delete(m.notes, eventID)
		return domain.Annotation{}, true, nil
	}
	a.UpdatedAt = now.UTC()
	m.notes[eventID] = a
	return a, true, nil
}

// Annotations returns the annotations of those of the user's events.
func (m *Events) Annotations(_ context.Context, userID string, eventIDs []string) (map[string]domain.Annotation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]domain.Annotation{}
	for _, id := range eventIDs {
		if _, ok := m.byUser[userID][id]; !ok {
			continue
		}
		if a, ok := m.notes[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}

// favourite reports whether the event's owner marked it. The caller holds
// the lock.
func (m *Events) favourite(se domain.StoredEvent) bool { return m.notes[se.ID].Favourite }
