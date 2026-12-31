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
	// Tags replaces the event's tags as a set; [] removes them.
	Tags *[]string `json:"tags"`
}

// annotationDTO is what a user added to an event. updated_at is absent when
// there is nothing.
type annotationDTO struct {
	Favourite bool       `json:"favourite"`
	Note      string     `json:"note"`
	Tags      []string   `json:"tags"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

func toAnnotationDTO(a domain.Annotation) annotationDTO {
	out := annotationDTO{Favourite: a.Favourite, Note: a.Note, Tags: a.Tags}
	if out.Tags == nil {
		out.Tags = []string{} // none is [] on the wire
	}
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
	a, err := s.App.Timeline.Annotate(r.Context(), uid, r.PathValue("id"),
		app.AnnotationChange{Favourite: req.Favourite, Note: req.Note, Tags: req.Tags})
	switch {
	case errors.Is(err, app.ErrNotFound):
		httpError(w, http.StatusNotFound, "event not found")
	case errors.Is(err, app.ErrNoAnnotationChange):
		httpError(w, http.StatusBadRequest, "nothing to change: send favourite, note or tags")
	case errors.Is(err, app.ErrBadTags):
		httpError(w, http.StatusBadRequest, app.ErrBadTags.Error())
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

// tagDTO is one entry of GET /api/tags.
type tagDTO struct {
	Tag    string `json:"tag"`
	Events int    `json:"events"`
}

// handleTags lists the caller's tags with their event counts (GET /api/tags).
func (s *Server) handleTags(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	tags, err := s.App.Timeline.Tags(r.Context(), uid)
	if err != nil {
		s.readError(w, r, err)
		return
	}
	out := make([]tagDTO, 0, len(tags))
	for _, t := range tags {
		out = append(out, tagDTO{Tag: t.Tag, Events: t.Events})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": out})
}
