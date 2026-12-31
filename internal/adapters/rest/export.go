package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// exportWriteTimeout bounds writing ONE event of an export to the client: it
// is renewed per line, so a slow export only has to keep finishing lines. The server has no global write timeout (media and uploads are
// long), so without it a client that stops reading would hold the export open
// for as long as it likes.
const exportWriteTimeout = 2 * time.Minute

// exportGate lets a user run one export at a time: an export reads the whole
// archive, and several of them in parallel are only ever a mistake or abuse.
// It is this process's gate: behind several replicas it is one per replica.
type exportGate struct {
	mu      sync.Mutex
	running map[string]struct{}
}

func (g *exportGate) enter(userID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, busy := g.running[userID]; busy {
		return false
	}
	if g.running == nil {
		g.running = map[string]struct{}{}
	}
	g.running[userID] = struct{}{}
	return true
}

func (g *exportGate) leave(userID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.running, userID)
}

// exportTrailerDTO is the last line of a complete export. A download that
// ends without it was cut off (a timeout, a restart, a lost connection).
type exportTrailerDTO struct {
	Export exportSummaryDTO `json:"export"`
}

type exportSummaryDTO struct {
	Complete bool `json:"complete"`
	Events   int  `json:"events"`
}

// handleExportEvents streams the caller's events as NDJSON: one event per
// line in timeline order, in the shape GET /api/events gives them, then one
// trailer line. It takes the timeline's filters (source, connection,
// category, type, q, favourite, tag, thread, from, to, tz) and neither cursor nor limit.
//
// "Complete" means the export reached the end of the timeline, not that it is
// a snapshot: an import or reprocess running meanwhile can add, move or remove
// events under it.
//
// Once the first line is out the status is spent, so a failure later can only
// end the stream early: the missing trailer is how a reader tells.
func (s *Server) handleExportEvents(w http.ResponseWriter, r *http.Request) {
	query, err := timelineQuery(r, false)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.Method == http.MethodHead { // the GET pattern matches HEAD: no body, so no walk
		w.Header().Set("Content-Type", "application/x-ndjson")
		return
	}
	if !s.exports.enter(query.UserID) {
		w.Header().Set("Retry-After", "30")
		httpError(w, http.StatusTooManyRequests, "an export of this account is already running")
		return
	}
	defer s.exports.leave(query.UserID)

	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	started, count := false, 0
	start := func() {
		if started {
			return
		}
		started = true
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", `attachment; filename="archivist-events.ndjson"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
	}
	err = s.App.Timeline.Export(r.Context(), query, func(events []domain.StoredEvent) error {
		start()
		if err := writeExportLines(w, rc, events); err != nil {
			return err
		}
		count += len(events)
		if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return errClientGone{err}
		}
		return nil
	})
	var gone errClientGone
	switch {
	case errors.As(err, &gone) || r.Context().Err() != nil:
		return // the client left; nothing to tell anyone
	case err != nil && !started:
		s.readError(w, r, err)
		return
	case err != nil:
		s.logger().Error("export ended early", "user", query.UserID, "events", count, "err", err)
		return
	}
	start() // an empty archive is a complete, empty export
	_ = rc.SetWriteDeadline(time.Now().Add(exportWriteTimeout))
	_ = enc.Encode(exportTrailerDTO{Export: exportSummaryDTO{Complete: true, Events: count}})
}

// errClientGone marks a write to the client that failed.
type errClientGone struct{ error }

// writeExportLines writes one page of events, a line each.
func writeExportLines(w http.ResponseWriter, rc *http.ResponseController, events []domain.StoredEvent) error {
	for _, e := range events {
		line, err := json.Marshal(toEventDTO(e))
		if err != nil {
			return err // ours, not the client's: the caller logs it
		}
		// Not every ResponseWriter has deadlines (tests); the real one does.
		_ = rc.SetWriteDeadline(time.Now().Add(exportWriteTimeout))
		if _, err := w.Write(append(line, '\n')); err != nil {
			return errClientGone{err}
		}
	}
	return nil
}
