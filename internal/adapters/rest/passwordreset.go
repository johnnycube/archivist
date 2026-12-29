package rest

import (
	"errors"
	"net/http"

	"github.com/johnnycube/archivist/internal/app"
)

// Password reset by email (app/passwordreset.go, ADR 0024). Both routes are
// for whoever is NOT logged in; a session changes nothing about them.

type resetRequestReq struct {
	Email string `json:"email"`
}

type resetReq struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// resetExpiredCode marks the answer to a link that does not work any more,
// for the page to offer a new one.
const resetExpiredCode = "reset_expired"

// handlePasswordResetRequest answers 202 for every address, known or not:
// whether a mail goes out is decided after the answer.
func (s *Server) handlePasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	var req resetRequestReq
	if !decode(w, r, &req) {
		return
	}
	err := s.App.Auth.RequestPasswordReset(r.Context(), req.Email, ipRateKey(s.clientIP(r))) // per /64, like the route's bucket
	var throttled *app.TooManyAttemptsError
	switch {
	case errors.Is(err, app.ErrPasswordResetUnavailable):
		httpError(w, http.StatusNotFound, "this server sends no password reset mails; ask its operator")
	case errors.Is(err, app.ErrInvalidEmail):
		httpError(w, http.StatusBadRequest, "a valid email address is required")
	case errors.As(err, &throttled):
		w.Header().Set("Retry-After", retryAfterSeconds(throttled.RetryAfter))
		httpError(w, http.StatusTooManyRequests, "too many requests; try again later")
	case err != nil:
		s.serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// handlePasswordReset sets the new password. It starts no session: the
// answer is 204 and the browser goes on to the login.
func (s *Server) handlePasswordReset(w http.ResponseWriter, r *http.Request) {
	var req resetReq
	if !decode(w, r, &req) {
		return
	}
	err := s.App.Auth.ResetPassword(r.Context(), req.Token, req.Password)
	switch {
	case errors.Is(err, app.ErrPasswordResetUnavailable):
		httpError(w, http.StatusNotFound, "this server sends no password reset mails; ask its operator")
	case errors.Is(err, app.ErrWeakPassword):
		httpError(w, http.StatusBadRequest, weakPasswordReason(err))
	case errors.Is(err, app.ErrPasswordResetExpired):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "this link does not work any more; ask for a new one",
			"code":  resetExpiredCode,
		})
	case err != nil:
		s.serverError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
