package rest

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// Passkeys (ADR 0022): a login with a WebAuthn credential, and the account
// page's list of them. A ceremony is two requests: one returns the options
// for navigator.credentials and a `ceremony` token, the next sends the
// browser's answer back with that token.

// passkeyDTO is one entry of GET /api/auth/passkeys. Neither the credential
// id nor the public key is on the wire: the list is for telling them apart.
type passkeyDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	// LastUsedAt is absent for a passkey nobody logged in with yet.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func toPasskeyDTO(p app.Passkey) passkeyDTO {
	out := passkeyDTO{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt.UTC()}
	if !p.LastUsedAt.IsZero() {
		at := p.LastUsedAt.UTC()
		out.LastUsedAt = &at
	}
	return out
}

// toPasskeyDTOs never returns nil: no passkeys is [] on the wire.
func toPasskeyDTOs(list []app.Passkey) []passkeyDTO {
	out := make([]passkeyDTO, 0, len(list))
	for _, p := range list {
		out = append(out, toPasskeyDTO(p))
	}
	return out
}

// ceremonyDTO starts a ceremony: Options goes to navigator.credentials as it
// is ({"publicKey": …}), Ceremony comes back with the answer.
type ceremonyDTO struct {
	Ceremony string          `json:"ceremony"`
	Options  json.RawMessage `json:"options"`
}

// passkeyRefused answers the errors the passkey handlers share and reports
// whether it did.
func (s *Server) passkeyRefused(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case s.unconfirmed(w, err, "password is wrong"):
	case errors.Is(err, app.ErrPasskeysUnavailable):
		httpError(w, http.StatusNotFound, "passkeys are not available on this server")
	case errors.Is(err, app.ErrCeremonyExpired):
		httpError(w, http.StatusConflict, "that took too long, or was answered already; start again")
	case errors.Is(err, app.ErrPasskeyRejected):
		s.logger().Info("passkey rejected", "err", err)
		httpError(w, http.StatusBadRequest, "the passkey was not accepted")
	case errors.Is(err, app.ErrPasskeyExists):
		httpError(w, http.StatusConflict, "this passkey is registered already")
	case errors.Is(err, app.ErrTooManyPasskeys):
		httpError(w, http.StatusConflict, "this account has as many passkeys as it can hold; remove one first")
	case errors.Is(err, app.ErrBadPasskeyName):
		httpError(w, http.StatusBadRequest, "a passkey name is at most 100 bytes of text")
	case errors.Is(err, app.ErrNotFound):
		httpError(w, http.StatusNotFound, "not found")
	default:
		s.serverError(w, r, err)
	}
	return true
}

func (s *Server) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	options, token, err := s.App.Auth.PasskeyLoginStart(r.Context())
	if s.passkeyRefused(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ceremonyDTO{Ceremony: token, Options: options})
}

type passkeyAnswer struct {
	Ceremony string          `json:"ceremony"`
	Response json.RawMessage `json:"response"`
}

func (s *Server) handlePasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var req passkeyAnswer
	if !decode(w, r, &req) {
		return
	}
	u, token, err := s.App.Auth.PasskeyLoginFinish(r.Context(), req.Ceremony, req.Response, s.sessionToken(r))
	if errors.Is(err, app.ErrInvalidCredentials) {
		// One answer for an unknown passkey, a wrong signature and an
		// account that is gone.
		httpError(w, http.StatusUnauthorized, "this passkey is not known here")
		return
	}
	if s.passkeyRefused(w, r, err) {
		return
	}
	s.setSession(w, r, token)
	writeJSON(w, http.StatusOK, toUserDTO(u, nil))
}

func (s *Server) handlePasskeys(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	list, err := s.App.Auth.ListPasskeys(r.Context(), uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": s.App.Auth.PasskeysEnabled(),
		"passkeys":  toPasskeyDTOs(list),
	})
}

// handlePasskeyRegisterOptions starts adding a passkey; the change is
// confirmed here, with the password or a recent login.
func (s *Server) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req passwordReq
	if !decode(w, r, &req) {
		return
	}
	options, token, err := s.App.Auth.PasskeyRegisterStart(r.Context(), uid, s.confirmation(r, req.Password))
	if s.passkeyRefused(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ceremonyDTO{Ceremony: token, Options: options})
}

func (s *Server) handlePasskeyRegister(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		passkeyAnswer
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, err := s.App.Auth.PasskeyRegisterFinish(r.Context(), uid, req.Ceremony, req.Name, req.Response)
	if s.passkeyRefused(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, toPasskeyDTO(p))
}

func (s *Server) handlePasskeyRemove(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		ID       string `json:"id"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	if s.passkeyRefused(w, r, s.App.Auth.RemovePasskey(r.Context(), uid, req.ID, s.confirmation(r, req.Password))) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
