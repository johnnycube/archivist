package rest

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// OIDC login over HTTP. The browser is sent to the provider from
// /api/auth/oidc/{id}/start and comes back to /api/auth/oidc/{id}/callback;
// in between, the attempt's secrets (state, nonce, PKCE verifier) live in a
// short-lived cookie, so a callback is accepted only by the browser that
// started it. Failures end on the login page with ?auth_error=<code>.
// /start?fresh=1 asks the provider to authenticate the person anew: the login
// that confirms a sensitive change of an account without a password.
//
// Linking a provider to the signed-in account starts with POST
// /api/auth/oidc/{id}/link (a session and the CSRF check, so no other site can
// start a link in the victim's browser; the body confirms it with the
// account's password, see app.Confirmation), which answers {"url": ...} for
// the SPA to navigate to; the same callback finishes it for the session's
// user and returns to /account?linked=<id> or /account?link_error=<code>.
// The attempt cookie is not what makes a link attempt genuine — it is not
// signed, and anyone can write one: the use case recorded the confirmed
// attempt on the session and links only against that record.
//
// GET /api/auth/logins lists the account's linked logins, POST
// /api/auth/logins/unlink removes one.

// oidcCookieName holds one login attempt; __Host- when Secure, like the
// session cookie, so no subdomain can plant one.
const oidcCookieName = "archivist_oidc"

// oidcAttemptTTL is how long a login attempt may take at the provider.
const oidcAttemptTTL = 10 * time.Minute

// oidcAttempt is the cookie's content.
type oidcAttempt struct {
	Provider string `json:"p"`
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	// Fresh is app.OIDCState.Fresh.
	Fresh bool `json:"f,omitempty"`
	// Link is the user a link attempt was started for ("" = a login). The
	// cookie is not signed: the callback only compares it with the session.
	Link string `json:"l,omitempty"`
}

type oidcProviderDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func toOIDCProviderDTOs(in []app.OIDCProviderInfo) []oidcProviderDTO {
	out := make([]oidcProviderDTO, 0, len(in))
	for _, p := range in {
		out = append(out, oidcProviderDTO{ID: p.ID, Name: p.Name})
	}
	return out
}

// authOptionsDTO is what the login page offers: password signup (when the
// operator opened it) and the identity providers.
type authOptionsDTO struct {
	Signup    bool              `json:"signup"`
	Providers []oidcProviderDTO `json:"providers"`
}

func (s *Server) handleAuthOptions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, authOptionsDTO{Signup: s.App.Auth.SignupOpen(), Providers: toOIDCProviderDTOs(s.App.Auth.OIDCProviders())})
}

func (s *Server) handleOIDCProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": toOIDCProviderDTOs(s.App.Auth.OIDCProviders())})
}

func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	authURL, st, err := s.App.Auth.OIDCStart(id, s.oidcRedirectURL(r, id), r.URL.Query().Get("fresh") == "1")
	if errors.Is(err, app.ErrOIDCUnknownProvider) {
		httpError(w, http.StatusNotFound, "unknown identity provider")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !s.setOIDCAttempt(w, r, st) {
		return
	}
	// nosemgrep: go.lang.security.injection.open-redirect.open-redirect -- authURL is the configured provider's authorization endpoint; the request contributes only the boolean "fresh"
	http.Redirect(w, r, authURL, http.StatusFound)
}

// setOIDCAttempt stores the attempt's secrets in the attempt cookie; false
// means the response has been written (an error).
func (s *Server) setOIDCAttempt(w http.ResponseWriter, r *http.Request, st app.OIDCState) bool {
	raw, err := json.Marshal(oidcAttempt{Provider: st.Provider, State: st.State, Nonce: st.Nonce, Verifier: st.Verifier, Fresh: st.Fresh, Link: st.LinkUserID})
	if err != nil {
		s.serverError(w, r, err)
		return false
	}
	http.SetCookie(w, s.oidcCookie(base64.RawURLEncoding.EncodeToString(raw), int(oidcAttemptTTL/time.Second)))
	return true
}

// finishOIDCLink completes a link attempt for the session's user and returns
// to the account page.
func (s *Server) finishOIDCLink(w http.ResponseWriter, r *http.Request, st app.OIDCState) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		// The confirmation is used up all the same.
		if st.State != "" && subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) == 1 {
			if err := s.App.Auth.OIDCAbandonLink(r.Context(), st.State, s.sessionToken(r)); err != nil {
				s.serverError(w, r, err)
				return
			}
		}
		s.oidcLinkFail(w, r, "denied", e+": "+q.Get("error_description"))
		return
	}
	uid, err := s.App.Auth.OIDCFinishLink(r.Context(), st, q.Get("state"), q.Get("code"), s.oidcRedirectURL(r, st.Provider), s.sessionToken(r))
	switch {
	case err == nil:
		s.logger().Info("oidc identity linked", "provider", st.Provider, "user", uid)
		http.Redirect(w, r, "/account?linked="+url.QueryEscape(st.Provider), http.StatusFound)
	case errors.Is(err, app.ErrIdentityTaken):
		s.oidcLinkFail(w, r, "identity_taken", err.Error())
	case errors.Is(err, app.ErrOIDCState), errors.Is(err, app.ErrOIDCUnknownProvider):
		s.oidcLinkFail(w, r, "expired", err.Error())
	case errors.Is(err, app.ErrNotFound):
		s.serverError(w, r, err)
	default:
		s.oidcLinkFail(w, r, "failed", err.Error())
	}
}

// oidcLinkFail returns to the account page with a reason code; the detail is
// logged, never shown.
func (s *Server) oidcLinkFail(w http.ResponseWriter, r *http.Request, code, detail string) {
	s.logger().Info("oidc link failed", "provider", r.PathValue("id"), "reason", code, "detail", detail)
	http.Redirect(w, r, "/account?link_error="+url.QueryEscape(code), http.StatusFound)
}

// handleOIDCLinkStart begins attaching provider id to the signed-in account,
// once the request is confirmed: it sets the attempt cookie and answers the
// provider URL to navigate to.
func (s *Server) handleOIDCLinkStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.Context().Value(userKey).(string)
	var req struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	authURL, st, err := s.App.Auth.OIDCStartLink(r.Context(), id, uid, s.confirmation(r, req.Password), s.oidcRedirectURL(r, id))
	if errors.Is(err, app.ErrOIDCUnknownProvider) {
		httpError(w, http.StatusNotFound, "unknown identity provider")
		return
	}
	if s.unconfirmed(w, err, "password is wrong") {
		return
	}
	if errors.Is(err, app.ErrOIDCState) { // the session ended while this ran
		httpError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !s.setOIDCAttempt(w, r, st) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": authURL})
}

// sessionDTO is one of the user's own live sessions. id names it for
// POST /api/auth/sessions/revoke; it is not the token and not its hash.
type sessionDTO struct {
	ID         string    `json:"id"`
	Client     string    `json:"client"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Current    bool      `json:"current"`
}

// linkedLoginDTO is one external login of the account. subject is the
// provider's id for the person; with provider it names the login to
// POST /api/auth/logins/unlink.
type linkedLoginDTO struct {
	Provider string `json:"provider"`
	// ProviderName is "" when the provider is no longer configured.
	ProviderName string    `json:"provider_name"`
	Subject      string    `json:"subject"`
	Email        string    `json:"email"`
	LinkedAt     time.Time `json:"linked_at"`
}

func (s *Server) handleLogins(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	logins, err := s.App.Auth.LinkedLogins(r.Context(), uid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]linkedLoginDTO, 0, len(logins))
	for _, l := range logins {
		out = append(out, linkedLoginDTO{
			Provider: l.Provider, ProviderName: l.ProviderName, Subject: l.Subject,
			Email: l.Email, LinkedAt: l.LinkedAt.UTC(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"logins": out})
}

// handleLoginUnlink removes one linked login. Every session of the account
// ends with it (whoever used that login may hold one); this browser gets a
// fresh one. Idempotent, like the use case: a login that is not the
// account's is answered the same way.
func (s *Server) handleLoginUnlink(w http.ResponseWriter, r *http.Request) {
	uid := r.Context().Value(userKey).(string)
	var req struct {
		Provider string `json:"provider"`
		Subject  string `json:"subject"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	token, removed, err := s.App.Auth.UnlinkLogin(r.Context(), uid, s.confirmation(r, req.Password), req.Provider, req.Subject)
	switch {
	case s.unconfirmed(w, err, "password is wrong"):
		return
	case errors.Is(err, app.ErrLastLogin):
		httpError(w, http.StatusConflict, "this is the only way to log in to the account; set a password or link another login first")
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if removed { // only then is the provider a name of ours, not the client's text
		s.logger().Info("oidc identity unlinked", "provider", req.Provider, "user", uid)
	}
	s.setSession(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, ok := s.oidcAttempt(r)
	http.SetCookie(w, s.oidcCookie("", -1)) // one callback per attempt
	if !ok || st.Provider != id {
		s.oidcFail(w, r, "expired", "no matching login attempt")
		return
	}
	q := r.URL.Query()
	if st.LinkUserID != "" {
		s.finishOIDCLink(w, r, st)
		return
	}
	if e := q.Get("error"); e != "" {
		s.oidcFail(w, r, "denied", e+": "+q.Get("error_description"))
		return
	}
	previous := s.sessionToken(r)
	u, token, err := s.App.Auth.OIDCFinish(r.Context(), st, q.Get("state"), q.Get("code"), s.oidcRedirectURL(r, id), previous)
	if err != nil {
		if code, known := oidcErrorCode(err); known {
			s.oidcFail(w, r, code, err.Error())
			return
		}
		s.serverError(w, r, err)
		return
	}
	s.logger().Info("oidc login", "provider", id, "user", u.ID)
	s.setSession(w, r, token)
	http.Redirect(w, r, "/", http.StatusFound)
}

// oidcErrorCode maps a failed login to the code the login page explains. A
// provider or network failure is "failed"; only unexpected errors (store
// failures) are not known here and become a 500.
func oidcErrorCode(err error) (string, bool) {
	switch {
	case errors.Is(err, app.ErrOIDCState):
		return "expired", true
	case errors.Is(err, app.ErrOIDCNoAccount):
		return "no_account", true
	case errors.Is(err, app.ErrOIDCNoEmail):
		return "no_email", true
	case errors.Is(err, app.ErrOIDCEmailInUse):
		return "email_in_use", true
	case errors.Is(err, app.ErrOIDCEmailUnverified):
		return "email_unverified", true
	case errors.Is(err, app.ErrOIDCUnknownProvider):
		return "expired", true
	case errors.Is(err, app.ErrNotFound), errors.Is(err, app.ErrIdentityTaken):
		return "", false
	}
	return "failed", true
}

// oidcFail sends the browser back to the login page with a reason code; the
// detail is logged, never shown (it may quote the provider).
func (s *Server) oidcFail(w http.ResponseWriter, r *http.Request, code, detail string) {
	s.logger().Info("oidc login failed", "provider", r.PathValue("id"), "reason", code, "detail", detail)
	http.Redirect(w, r, "/?auth_error="+url.QueryEscape(code), http.StatusFound)
}

// oidcAttempt reads the attempt cookie; any defect counts as no attempt.
func (s *Server) oidcAttempt(r *http.Request) (app.OIDCState, bool) {
	c, err := r.Cookie(s.oidcCookieName())
	if err != nil || c.Value == "" {
		return app.OIDCState{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return app.OIDCState{}, false
	}
	var a oidcAttempt
	if err := json.Unmarshal(raw, &a); err != nil || a.State == "" || a.Verifier == "" || a.Nonce == "" {
		return app.OIDCState{}, false
	}
	return app.OIDCState{Provider: a.Provider, State: a.State, Nonce: a.Nonce, Verifier: a.Verifier, Fresh: a.Fresh, LinkUserID: a.Link}, true
}

func (s *Server) oidcCookieName() string {
	if s.Secure {
		return "__Host-" + oidcCookieName
	}
	return oidcCookieName
}

// oidcCookie is the attempt cookie: HttpOnly, and SameSite=Lax so that the
// provider's redirect back — a top-level navigation — still carries it.
func (s *Server) oidcCookie(value string, maxAge int) *http.Cookie {
	// Secure follows COOKIE_SECURE exactly as the session cookie does.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
	return &http.Cookie{ //nolint:gosec // Secure is COOKIE_SECURE (off only for plain-HTTP dev); HttpOnly and SameSite are set
		Name: s.oidcCookieName(), Value: value, Path: "/", HttpOnly: true,
		Secure: s.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	}
}

// oidcRedirectURL is this server's callback for provider id as the request
// reached it. Behind a reverse proxy the scheme comes from X-Forwarded-Proto
// when the proxy is trusted (TRUSTED_PROXIES); otherwise Secure cookies imply
// https. A provider's configured RedirectURL overrides this in the use case.
func (s *Server) oidcRedirectURL(r *http.Request, id string) string {
	scheme := "http"
	if r.TLS != nil || s.Secure {
		scheme = "https"
	}
	if s.TrustedProxies > 0 {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
			scheme = p
		}
	}
	return scheme + "://" + r.Host + "/api/auth/oidc/" + url.PathEscape(id) + "/callback"
}
