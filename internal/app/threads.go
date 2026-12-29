package app

import "context"

// ThreadKey names one conversation: the events of one connection at one
// source that carry the same thread id. A thread id alone names nothing —
// two connections, or two sources, can use the same one.
type ThreadKey struct {
	AccountID string
	SourceID  string
	ThreadID  string
}

// inThread resolves q.ThreadOf — "the conversation this event is part of" —
// to q.Thread. The event is looked up as the query's user's, so the id of
// somebody else's event names no conversation: ErrNotFound, as for an event
// that does not exist or is part of none.
func (s TimelineService) inThread(ctx context.Context, q Query) (Query, error) {
	// Only this resolution makes a key: one a caller set is not taken over.
	q.Thread = nil
	if q.ThreadOf == "" {
		return q, nil
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	ev, ok, err := s.Events.Get(ctx, q.UserID, q.ThreadOf)
	if err != nil {
		return q, timedOut(ctx, err)
	}
	if !ok || ev.ThreadExternalID == "" {
		return q, ErrNotFound
	}
	q.Thread = &ThreadKey{AccountID: ev.AccountID, SourceID: ev.SourceID, ThreadID: ev.ThreadExternalID}
	return q, nil
}
