package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// sessionDTO is one of the user's own live sessions. id names it for
// POST /api/auth/sessions/revoke; it is not the token and not its hash.
type sessionDTO struct {
	ID         string    `json:"id"`
	Client     string    `json:"client"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Current    bool      `json:"current"`
}

// handleSessions lists the caller's own live sessions.
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	sessions, err := s.App.Auth.ListSessions(r.Context(), uid, s.sessionToken(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]sessionDTO, 0, len(sessions))
	for _, sess := range sessions {
		out = append(out, sessionDTO{
			ID: sess.ID, Client: sess.Client, CreatedAt: sess.CreatedAt.UTC(),
			LastSeenAt: sess.LastSeenAt.UTC(), Current: sess.Current,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

// handleSessionRevoke ends one of the caller's sessions. Ending a session only
// takes access away, so it asks for no confirmation — like logging out.
func (s *Server) handleSessionRevoke(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &req) {
		return
	}
	current, err := s.App.Auth.RevokeSession(r.Context(), uid, req.ID, s.sessionToken(r))
	switch {
	case errors.Is(err, app.ErrNotFound):
		httpError(w, http.StatusNotFound, "no such session")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if current { // that was a logout
		s.clearSession(w)
	}
	s.logger().Info("session revoked by its owner", "user", uid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSessionRevokeOthers ends every session of the caller but this one.
func (s *Server) handleSessionRevokeOthers(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	n, err := s.App.Auth.RevokeOtherSessions(r.Context(), uid, s.sessionToken(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.logger().Info("other sessions revoked by their owner", "user", uid, "revoked", n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": n})
}

// withClient tells the use cases where the request came from (the address
// the rate limits use, and the User-Agent), for the audit log.
func (s *Server) withClient(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := app.Client{IP: s.clientIP(r), Agent: r.UserAgent()}
		next.ServeHTTP(w, r.WithContext(app.WithClient(r.Context(), c)))
	})
}

// activityDTO is one entry of the account's audit log. action is one of a
// fixed set of names (app.Audit*); detail says which provider it concerned.
type activityDTO struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Detail string    `json:"detail"`
	IP     string    `json:"ip"`
	Client string    `json:"client"`
}

// handleActivity lists what recently happened to the caller's account.
func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	entries, err := s.App.Auth.Activity(r.Context(), uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]activityDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, activityDTO{At: e.At.UTC(), Action: e.Action, Detail: e.Detail, IP: e.IP, Client: e.Client})
	}
	writeJSON(w, http.StatusOK, map[string]any{"activity": out})
}
