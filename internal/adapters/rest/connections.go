package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// connectionDTO is one entry of GET /api/connections: an account at a source
// that imports went into. Its id is what the timeline's `connection` filter
// takes; it names nothing outside this user's archive.
type connectionDTO struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
	Events    int       `json:"events"`
}

func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	list, err := s.App.Timeline.Connections(r.Context(), uid)
	if err != nil {
		s.readError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": toConnectionDTOs(list)})
}

// labelTakenCode marks the refusal of a label another connection of the
// source has, for the form to say so next to its field.
const labelTakenCode = "label_taken"

// handleRenameConnection gives one of the user's connections another label
// and answers with the connection as it is then
// (POST /api/connections/{id}/rename).
func (s *Server) handleRenameConnection(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		Label *string `json:"label"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Label == nil {
		httpError(w, http.StatusBadRequest, "label is missing")
		return
	}
	conn, err := s.App.Timeline.RenameConnection(r.Context(), uid, r.PathValue("id"), *req.Label)
	switch {
	case errors.Is(err, app.ErrBadLabel):
		httpError(w, http.StatusBadRequest, app.ErrBadLabel.Error())
	case errors.Is(err, app.ErrNotFound):
		httpError(w, http.StatusNotFound, "connection not found")
	case errors.Is(err, app.ErrLabelTaken):
		writeJSON(w, http.StatusConflict, map[string]string{"error": app.ErrLabelTaken.Error(), "code": labelTakenCode})
	case errors.Is(err, app.ErrJobBusy):
		httpError(w, http.StatusConflict, "an import of this connection is queued or running; rename it when that has finished")
	case errors.Is(err, app.ErrQueryTimeout):
		httpError(w, http.StatusServiceUnavailable, app.ErrQueryTimeout.Error())
	case err != nil:
		s.serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, toConnectionDTO(conn))
	}
}

func toConnectionDTO(a app.SourceAccount) connectionDTO {
	return connectionDTO{ID: a.ID, Source: a.Source, Label: a.Label, CreatedAt: a.CreatedAt.UTC(), Events: a.Events}
}

// toConnectionDTOs never returns nil: no connections is [] on the wire.
func toConnectionDTOs(list []app.SourceAccount) []connectionDTO {
	out := make([]connectionDTO, 0, len(list))
	for _, a := range list {
		out = append(out, toConnectionDTO(a))
	}
	return out
}
