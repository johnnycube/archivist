package rest

import (
	"net/http"
	"time"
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
	out := make([]connectionDTO, 0, len(list))
	for _, a := range list {
		out = append(out, connectionDTO{ID: a.ID, Source: a.Source, Label: a.Label, CreatedAt: a.CreatedAt.UTC(), Events: a.Events})
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": out})
}
