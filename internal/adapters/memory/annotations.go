package memory

import (
	"context"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

var _ app.Annotations = (*Events)(nil)

// annotationKey is the event's upsert key: an annotation outlives the event
// row and finds it again after a new import.
func annotationKey(se domain.StoredEvent) string {
	return se.AccountID + "\x00" + se.SourceID + "\x00" + se.ExternalID
}

// Annotate stores a for the user's event; an empty one removes what is there.
func (m *Events) Annotate(_ context.Context, userID, eventID string, a domain.Annotation) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	se, ok := m.byUser[userID][eventID]
	if !ok {
		return false, nil
	}
	if a.Empty() {
		delete(m.notes[userID], annotationKey(se))
		return true, nil
	}
	if m.notes[userID] == nil {
		m.notes[userID] = map[string]domain.Annotation{}
	}
	a.UpdatedAt = a.UpdatedAt.UTC()
	m.notes[userID][annotationKey(se)] = a
	return true, nil
}

// Annotations returns the annotations of those of the user's events.
func (m *Events) Annotations(_ context.Context, userID string, eventIDs []string) (map[string]domain.Annotation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]domain.Annotation{}
	for _, id := range eventIDs {
		se, ok := m.byUser[userID][id]
		if !ok {
			continue
		}
		if a, ok := m.notes[userID][annotationKey(se)]; ok {
			out[id] = a
		}
	}
	return out, nil
}

// favourite reports whether the user marked se. The caller holds the lock.
func (m *Events) favourite(se domain.StoredEvent) bool {
	return m.notes[se.UserID][annotationKey(se)].Favourite
}
