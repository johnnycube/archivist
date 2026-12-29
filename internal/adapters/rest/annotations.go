package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

// annotationReq is a change: a part that is absent stays as it is, so that
// a star never overwrites a note the sender has not seen. {"favourite":
// false, "note": ""} removes the annotation.
type annotationReq struct {
	Favourite *bool   `json:"favourite"`
	Note      *string `json:"note"`
}

// annotationDTO is what a user added to an event. updated_at is absent when
// there is nothing.
type annotationDTO struct {
	Favourite bool       `json:"favourite"`
	Note      string     `json:"note"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

func toAnnotationDTO(a domain.Annotation) annotationDTO {
	out := annotationDTO{Favourite: a.Favourite, Note: a.Note}
	if !a.UpdatedAt.IsZero() {
		at := a.UpdatedAt.UTC()
		out.UpdatedAt = &at
	}
	return out
}

// handleAnnotate changes the favourite mark, the note or both of one of the
// user's events and answers with what the event has then (POST /api/events/{id}/annotation).
func (s *Server) handleAnnotate(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req annotationReq
	if !decode(w, r, &req) {
		return
	}
	a, err := s.App.Timeline.Annotate(r.Context(), uid, r.PathValue("id"), req.Favourite, req.Note)
	switch {
	case errors.Is(err, app.ErrNotFound):
		httpError(w, http.StatusNotFound, "event not found")
	case errors.Is(err, app.ErrNoAnnotationChange):
		httpError(w, http.StatusBadRequest, "nothing to change: send favourite, note or both")
	case errors.Is(err, app.ErrBadNote):
		httpError(w, http.StatusBadRequest, "a note is at most 4096 bytes of text")
	case errors.Is(err, app.ErrAnnotationsUnavailable):
		httpError(w, http.StatusNotFound, "annotations are not available on this server")
	case err != nil:
		s.serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, toAnnotationDTO(a))
	}
}
