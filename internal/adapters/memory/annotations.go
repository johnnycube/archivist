package memory

import (
	"context"
	"slices"
	"sort"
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
	if change.Tags != nil {
		a.Tags = slices.Clone(*change.Tags)
		slices.Sort(a.Tags)
		if len(a.Tags) == 0 {
			a.Tags = nil
		}
	}
	if a.Empty() {
		delete(m.notes, eventID)
		return domain.Annotation{}, true, nil
	}
	a.UpdatedAt = now.UTC()
	m.notes[eventID] = a
	a.Tags = slices.Clone(a.Tags)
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
			a.Tags = slices.Clone(a.Tags)
			out[id] = a
		}
	}
	return out, nil
}

// Tags counts the user's tags over their events.
func (m *Events) Tags(_ context.Context, userID string) ([]app.TagCount, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	counts := map[string]int{}
	for id := range m.byUser[userID] {
		for _, tag := range m.notes[id].Tags {
			counts[tag]++
		}
	}
	out := make([]app.TagCount, 0, len(counts))
	for tag, n := range counts {
		out = append(out, app.TagCount{Tag: tag, Events: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tag < out[j].Tag })
	return out, nil
}

// annotated reports whether the event passes the filters that look at what
// its owner added: the favourite mark and the tags. The caller holds the
// lock.
func (m *Events) annotated(se domain.StoredEvent, q app.Query) bool {
	a := m.notes[se.ID]
	if q.Favourites && !a.Favourite {
		return false
	}
	if len(q.Tags) > 0 && !slices.ContainsFunc(a.Tags, func(tag string) bool { return slices.Contains(q.Tags, tag) }) {
		return false
	}
	return true
}
