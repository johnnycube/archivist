package postgres

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

var _ app.Annotations = (*Events)(nil)

// favouriteFilter narrows a query over events to the user's favourites. The
// columns are qualified: inside the subquery a bare name would be its own.
const favouriteFilter = ` AND EXISTS (SELECT 1 FROM event_annotations a
  WHERE a.event_id = events.id AND a.user_id = events.user_id AND a.favourite)`

// tagFilter narrows to the events with at least one of the tags in its
// one parameter, a text[].
const tagFilter = ` AND EXISTS (SELECT 1 FROM event_annotations a
  WHERE a.event_id = events.id AND a.user_id = events.user_id AND a.tags && $%d::text[])`

// Annotate merges change into the event's annotation in one statement —
// the event is looked up as the user's and the stored parts are read and
// written together — and removes the row when nothing is left of it.
func (s *Events) Annotate(ctx context.Context, userID, eventID string, change app.AnnotationChange, now time.Time) (domain.Annotation, bool, error) {
	if !isUUID(userID) || !isUUID(eventID) {
		return domain.Annotation{}, false, nil
	}
	var (
		fav  sql.NullBool
		note sql.NullString
		tags any // NULL = unchanged
		a    domain.Annotation
	)
	if change.Tags != nil {
		set := make([]string, len(*change.Tags))
		for i, tag := range *change.Tags {
			set[i] = clean(tag)
		}
		slices.Sort(set)
		tags = pq.Array(set)
	}
	if change.Favourite != nil {
		fav = sql.NullBool{Bool: *change.Favourite, Valid: true}
	}
	if change.Note != nil {
		note = sql.NullString{String: clean(*change.Note), Valid: true}
	}
	err := s.db.QueryRowContext(ctx, `
INSERT INTO event_annotations (event_id, user_id, favourite, note, updated_at, tags)
SELECT id, user_id, COALESCE($3::boolean, false), COALESCE($4::text, ''), $5, COALESCE($6::text[], '{}')
FROM events WHERE user_id = $1 AND id = $2
ON CONFLICT (event_id) DO UPDATE
  SET favourite = COALESCE($3::boolean, event_annotations.favourite),
      note = COALESCE($4::text, event_annotations.note), updated_at = $5,
      tags = COALESCE($6::text[], event_annotations.tags)
RETURNING favourite, note, updated_at, tags`, userID, eventID, fav, note, now.UTC(), tags).
		Scan(&a.Favourite, &a.Note, &a.UpdatedAt, pq.Array(&a.Tags))
	var pqErr *pq.Error
	if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &pqErr) && pqErr.Code == "23503") {
		// No such event of this user — or it was deleted this instant.
		return domain.Annotation{}, false, nil
	}
	if err != nil {
		return domain.Annotation{}, false, err
	}
	if len(a.Tags) == 0 {
		a.Tags = nil
	}
	if !a.Empty() {
		a.UpdatedAt = a.UpdatedAt.UTC()
		return a, true, nil
	}
	// Nothing left: no row. Only while it is still empty — a change that
	// came in between keeps its row.
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM event_annotations WHERE event_id = $1 AND user_id = $2 AND NOT favourite AND note = '' AND tags = '{}'`, eventID, userID)
	return domain.Annotation{}, true, err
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
SELECT event_id, favourite, note, updated_at, tags FROM event_annotations
WHERE user_id = $1 AND event_id = ANY($2::uuid[])`, userID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var (
			id string
			a  domain.Annotation
		)
		if err := rows.Scan(&id, &a.Favourite, &a.Note, &a.UpdatedAt, pq.Array(&a.Tags)); err != nil {
			return nil, err
		}
		if len(a.Tags) == 0 {
			a.Tags = nil
		}
		a.UpdatedAt = a.UpdatedAt.UTC()
		out[id] = a
	}
	return out, rows.Err()
}

// Tags counts the user's tags over their annotations (the partial index of
// 0033 holds the tagged rows).
func (s *Events) Tags(ctx context.Context, userID string) ([]app.TagCount, error) {
	out := []app.TagCount{}
	if !isUUID(userID) {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT tag, count(*) FROM event_annotations a, unnest(a.tags) AS tag
WHERE a.user_id = $1 AND a.tags <> '{}' GROUP BY tag ORDER BY tag COLLATE "C"`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }() // read errors surface through rows.Err
	for rows.Next() {
		var tc app.TagCount
		if err := rows.Scan(&tc.Tag, &tc.Events); err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}
