package rest

import (
	"errors"
	"net/http"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// Two-factor login (ADR 0021): the account page switches it on and off, the
// login asks for the code.

// The "code" values of a login that stopped at the second factor: the
// password was right and the client should ask for a code, or the code was
// not accepted.
const (
	secondFactorRequiredCode = "second_factor_required"
	secondFactorInvalidCode  = "second_factor_invalid"
)

// twoFactorDTO is GET /api/auth/two-factor.
type twoFactorDTO struct {
	// Available is false when this server has no two-factor login.
	Available bool `json:"available"`
	Enabled   bool `json:"enabled"`
	// EnabledAt is absent while it is off.
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
	// RecoveryCodes is how many unused recovery codes are left.
	RecoveryCodes int `json:"recovery_codes"`
}

func (s *Server) handleTwoFactor(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	st, err := s.App.Auth.TwoFactor(r.Context(), uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := twoFactorDTO{Available: st.Available, Enabled: st.Enabled, RecoveryCodes: st.RecoveryCodes}
	if st.Enabled {
		at := st.EnabledAt.UTC()
		out.EnabledAt = &at
	}
	writeJSON(w, http.StatusOK, out)
}

// twoFactorRefused answers the errors every two-factor change shares and
// reports whether it did.
func (s *Server) twoFactorRefused(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case s.unconfirmed(w, err, "password is wrong"):
	case errors.Is(err, app.ErrInvalidSecondFactor):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "that code is not right; check the clock of your phone and try the next code",
			"code":  secondFactorInvalidCode,
		})
	case errors.Is(err, app.ErrSecondFactorEnabled):
		httpError(w, http.StatusConflict, "two-factor login is already on")
	case errors.Is(err, app.ErrSecondFactorOff):
		httpError(w, http.StatusConflict, "no setup in progress, or it took too long; start it again")
	case errors.Is(err, app.ErrNoPassword):
		httpError(w, http.StatusConflict, "this account has no password to protect; set one first")
	case errors.Is(err, app.ErrSecondFactorUnavailable):
		httpError(w, http.StatusNotFound, "two-factor login is not available on this server")
	default:
		s.serverError(w, r, err)
	}
	return true
}

type passwordReq struct {
	Password string `json:"password"`
}

// handleTwoFactorSetup starts the setup: the answer carries the secret, once.
func (s *Server) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req passwordReq
	if !decode(w, r, &req) {
		return
	}
	e, err := s.App.Auth.TwoFactorSetup(r.Context(), uid, s.confirmation(r, req.Password))
	if s.twoFactorRefused(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": e.Secret, "uri": e.URI})
}

// handleTwoFactorEnable completes it with a first code; the answer carries
// the recovery codes, once.
func (s *Server) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &req) {
		return
	}
	codes, err := s.App.Auth.TwoFactorEnable(r.Context(), uid, req.Code)
	var throttled *app.TooManyAttemptsError
	if errors.As(err, &throttled) { // here it is codes that were wrong, not passwords
		w.Header().Set("Retry-After", retryAfterSeconds(throttled.RetryAfter))
		httpError(w, http.StatusTooManyRequests, "too many wrong codes; try again later")
		return
	}
	if s.twoFactorRefused(w, r, err) {
		return
	}
	s.logger().Info("two-factor login enabled", "user", uid)
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

// handleTwoFactorCancel drops a setup in progress (nothing else).
func (s *Server) handleTwoFactorCancel(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	if s.twoFactorRefused(w, r, s.App.Auth.TwoFactorCancel(r.Context(), uid)) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req passwordReq
	if !decode(w, r, &req) {
		return
	}
	if s.twoFactorRefused(w, r, s.App.Auth.TwoFactorDisable(r.Context(), uid, s.confirmation(r, req.Password))) {
		return
	}
	s.logger().Info("two-factor login disabled", "user", uid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTwoFactorRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req passwordReq
	if !decode(w, r, &req) {
		return
	}
	codes, err := s.App.Auth.TwoFactorRecoveryCodes(r.Context(), uid, s.confirmation(r, req.Password))
	if s.twoFactorRefused(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}
