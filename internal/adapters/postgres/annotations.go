package postgres

import (
	"context"

	"github.com/lib/pq"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

var _ app.Annotations = (*Events)(nil)

// favouriteFilter narrows a query over events to the user's favourites. The
// columns are qualified: inside the subquery a bare name would be its own.
const favouriteFilter = ` AND EXISTS (SELECT 1 FROM event_annotations a
  WHERE a.user_id = events.user_id AND a.account_id = events.account_id
    AND a.source_id = events.source_id AND a.external_id = events.external_id AND a.favourite)`

// Annotate stores a for the user's event, or removes what is stored when a
// is empty. One statement each: the event is looked up and annotated
// together, so an event deleted meanwhile leaves nothing behind.
func (s *Events) Annotate(ctx context.Context, userID, eventID string, a domain.Annotation) (bool, error) {
	if !isUUID(userID) || !isUUID(eventID) {
		return false, nil
	}
	if a.Empty() {
		var found int
		err := s.db.QueryRowContext(ctx, `
WITH ev AS (SELECT user_id, account_id, source_id, external_id FROM events WHERE user_id = $1 AND id = $2),
gone AS (
  DELETE FROM event_annotations a USING ev
  WHERE a.user_id = ev.user_id AND a.account_id = ev.account_id
    AND a.source_id = ev.source_id AND a.external_id = ev.external_id)
SELECT count(*) FROM ev`, userID, eventID).Scan(&found)
		return found == 1, err
	}
	return affectedOne(s.db.ExecContext(ctx, `
INSERT INTO event_annotations (user_id, account_id, source_id, external_id, favourite, note, updated_at)
SELECT user_id, account_id, source_id, external_id, $3, $4, $5 FROM events WHERE user_id = $1 AND id = $2
ON CONFLICT (user_id, account_id, source_id, external_id) DO UPDATE
  SET favourite = EXCLUDED.favourite, note = EXCLUDED.note, updated_at = EXCLUDED.updated_at`,
		userID, eventID, a.Favourite, clean(a.Note), a.UpdatedAt.UTC()))
}

// Annotations returns the annotations of those of the user's events.
func (s *Events) Annotations(ctx context.Context, userID string, eventIDs []string) (map[string]domain.Annotation, error) {
	out := map[string]domain.Annotation{}
	ids := make([]string, 0, len(eventIDs))
	for _, id := range eventIDs {
		if isUUID(id) {
			ids = append(ids, id)
		}
	}
	if !isUUID(userID) || len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT e.id, a.favourite, a.note, a.updated_at
FROM events e JOIN event_annotations a
  ON a.user_id = e.user_id AND a.account_id = e.account_id
 AND a.source_id = e.source_id AND a.external_id = e.external_id
WHERE e.user_id = $1 AND e.id = ANY($2::uuid[])`, userID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var (
			id string
			a  domain.Annotation
		)
		if err := rows.Scan(&id, &a.Favourite, &a.Note, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.UpdatedAt = a.UpdatedAt.UTC()
		out[id] = a
	}
	return out, rows.Err()
}
