package memory

import (
	"context"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

var _ app.Annotations = (*Events)(nil)

// Annotate stores a for the user's event; an empty one removes what is there.
func (m *Events) Annotate(_ context.Context, userID, eventID string, a domain.Annotation) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byUser[userID][eventID]; !ok {
		return false, nil
	}
	if a.Empty() {
		delete(m.notes, eventID)
		return true, nil
	}
	a.UpdatedAt = a.UpdatedAt.UTC()
	m.notes[eventID] = a
	return true, nil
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
