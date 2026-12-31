package rest_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

// fakeIDP stands in for an identity provider: it accepts the code "good" when
// the verifier and nonce are the ones it saw in the authorization URL.
type fakeIDP struct {
	nonce, verifier string
	claims          app.OIDCClaims
	fresh           bool // what the last AuthCodeURL was asked
}

func (f *fakeIDP) AuthCodeURL(state, nonce, verifier, redirectURL string, fresh bool) string {
	f.fresh = fresh
	f.nonce, f.verifier = nonce, verifier
	return "https://idp.example/auth?" + url.Values{"state": {state}, "redirect_uri": {redirectURL}}.Encode()
}

func (f *fakeIDP) Exchange(_ context.Context, code, verifier, nonce, _ string) (app.OIDCClaims, error) {
	if code != "good" || verifier != f.verifier || nonce != f.nonce {
		return app.OIDCClaims{}, context.DeadlineExceeded // any provider error
	}
	return f.claims, nil
}

func oidcHandler(t *testing.T, idp *fakeIDP, autoSignup bool) http.Handler {
	t.Helper()
	deps := newDeps(t)
	deps.OIDC = []app.OIDCProviderConfig{{ID: "idp", Name: "Example IdP", Provider: idp, AutoSignup: autoSignup, LinkByEmail: true}}
	return rest.New(app.New(deps), false).Handler()
}

// startLogin hits /start and returns the attempt cookie and the state the
// provider would echo back.
func startLogin(t *testing.T, h http.Handler) (*http.Cookie, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/start", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("start = %d: %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || loc.Host != "idp.example" {
		t.Fatalf("Location = %q, %v", rec.Header().Get("Location"), err)
	}
	if got := loc.Query().Get("redirect_uri"); got != "http://example.com/api/auth/oidc/idp/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	var attempt *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "archivist_oidc" {
			attempt = c
		}
	}
	if attempt == nil || attempt.Value == "" || !attempt.HttpOnly || attempt.SameSite != http.SameSiteLaxMode || attempt.MaxAge <= 0 {
		t.Fatalf("attempt cookie = %+v", attempt)
	}
	return attempt, loc.Query().Get("state")
}

func callback(h http.Handler, attempt *http.Cookie, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+query, nil)
	if attempt != nil {
		req.AddCookie(attempt)
	}
	h.ServeHTTP(rec, req)
	return rec
}

func TestOIDCLoginRoundTrip(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: true}}
	h := oidcHandler(t, idp, true)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc", nil))
	var list struct{ Providers []struct{ ID, Name string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Providers) != 1 || list.Providers[0].ID != "idp" || list.Providers[0].Name != "Example IdP" {
		t.Fatalf("providers = %s, %v", rec.Body.String(), err)
	}

	attempt, state := startLogin(t, h)
	rec = callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode())
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("callback = %d %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case rest.CookieName:
			session = c
		case "archivist_oidc":
			if c.MaxAge >= 0 {
				t.Error("attempt cookie not cleared after the callback")
			}
		}
	}
	if session == nil || session.Value == "" {
		t.Fatal("no session cookie after the callback")
	}
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/me", nil)
	req.AddCookie(session)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var me struct {
		Email       string `json:"email"`
		HasPassword bool   `json:"has_password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &me); rec.Code != 200 || err != nil || me.Email != "me@example.com" || me.HasPassword {
		t.Errorf("me = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
}

func TestOIDCCallbackRefusals(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@example.com", EmailVerified: true}}
	h := oidcHandler(t, idp, false) // no auto-signup
	attempt, state := startLogin(t, h)
	for _, tc := range []struct {
		name    string
		cookie  *http.Cookie
		query   string
		wantErr string
	}{
		{"no attempt cookie", nil, "state=" + state + "&code=good", "expired"},
		{"wrong state", attempt, "state=other&code=good", "expired"},
		{"provider refused", attempt, "error=access_denied&error_description=nope", "denied"},
		{"bad code", attempt, "state=" + state + "&code=bad", "failed"},
		{"no account", attempt, "state=" + state + "&code=good", "no_account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := callback(h, tc.cookie, tc.query)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?auth_error="+tc.wantErr {
				t.Errorf("callback = %d %q, want a redirect with auth_error=%s", rec.Code, rec.Header().Get("Location"), tc.wantErr)
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == rest.CookieName && c.Value != "" {
					t.Error("a session cookie was set on a failed login")
				}
			}
		})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/nope/start", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("start with an unknown provider = %d", rec.Code)
	}
}

func TestOIDCRedirectURLFollowsTrustedProxy(t *testing.T) {
	idp := &fakeIDP{}
	deps := newDeps(t)
	deps.OIDC = []app.OIDCProviderConfig{{ID: "idp", Name: "IdP", Provider: idp}}
	srv := rest.New(app.New(deps), false)
	srv.TrustedProxies = 1
	h := srv.Handler()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/start", nil)
	req.Host = "archive.example"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if got := loc.Query().Get("redirect_uri"); got != "https://archive.example/api/auth/oidc/idp/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
}

// linkConfirm is the body that confirms a link or an unlink for the account
// signup makes.
const linkConfirm = `{"password":"password123"}`

// startLink POSTs /link with the session and returns the attempt cookie and
// the state the provider would echo back.
func startLink(t *testing.T, h http.Handler, session *http.Cookie) (*http.Cookie, string) {
	t.Helper()
	rec := request(h, "POST", "/api/auth/oidc/idp/link", linkConfirm, nil, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("link start = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	loc, err := url.Parse(body.URL)
	if err != nil || loc.Host != "idp.example" {
		t.Fatalf("url = %q, %v", body.URL, err)
	}
	attempt := cookieNamed(rec, "archivist_oidc")
	if attempt == nil || attempt.Value == "" {
		t.Fatal("no attempt cookie")
	}
	return attempt, loc.Query().Get("state")
}

func TestOIDCLinkFromAccountPage(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h) // me@x.com, a password account

	if rec := request(h, "POST", "/api/auth/oidc/idp/link", linkConfirm, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("link start without a session = %d; want 401", rec.Code)
	}
	if rec := request(h, "POST", "/api/auth/oidc/idp/link", linkConfirm, map[string]string{"Sec-Fetch-Site": "cross-site"}, session); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site link start = %d; want 403", rec.Code)
	}
	if rec := request(h, "POST", "/api/auth/oidc/nope/link", linkConfirm, nil, session); rec.Code != http.StatusNotFound {
		t.Errorf("link start with an unknown provider = %d; want 404", rec.Code)
	}
	// A session alone does not link a login: the password confirms it.
	for _, body := range []string{`{}`, `{"password":""}`, `{"password":"not-the-password"}`} {
		// (Another client address: the route's per-IP limit is not the subject.)
		rec := request(h, "POST", "/api/auth/oidc/idp/link", body, map[string]string{"RemoteAddr": "192.0.2.50:1"}, session)
		if rec.Code != http.StatusForbidden || cookieNamed(rec, "archivist_oidc") != nil {
			t.Errorf("link start with body %s = %d, attempt cookie %v; want 403 and none", body, rec.Code, cookieNamed(rec, "archivist_oidc"))
		}
	}
	if rec := request(h, "POST", "/api/auth/oidc/idp/link", "", map[string]string{"RemoteAddr": "192.0.2.50:1"}, session); rec.Code != http.StatusBadRequest {
		t.Errorf("link start without a body = %d; want 400", rec.Code)
	}

	// Before linking, the provider login is refused: the password account's
	// email was never verified, so it is not linked by email.
	attempt, state := startLogin(t, h)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") != "/?auth_error=email_in_use" {
		t.Fatalf("provider login before linking = %q; want email_in_use", rec.Header().Get("Location"))
	}

	// A link callback without the session that started it does not link.
	attempt, state = startLink(t, h, session)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") != "/account?link_error=expired" {
		t.Errorf("link callback without a session = %q; want link_error=expired", rec.Header().Get("Location"))
	}
	attempt, state = startLink(t, h, session)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+url.Values{"state": {state}, "code": {"good"}}.Encode(), nil)
	req.AddCookie(attempt)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account?linked=idp" {
		t.Fatalf("link callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if c := cookieNamed(rec, rest.CookieName); c != nil && c.Value != "" {
		t.Error("linking replaced the session")
	}
	var me struct {
		Linked []string `json:"linked_providers"`
	}
	if rec := request(h, "GET", "/api/auth/me", "", nil, session); json.Unmarshal(rec.Body.Bytes(), &me) != nil || len(me.Linked) != 1 || me.Linked[0] != "idp" {
		t.Errorf("me after linking = %s", rec.Body.String())
	}
	// Now the provider logs in to this account.
	attempt, state = startLogin(t, h)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") != "/" {
		t.Errorf("provider login after linking = %q; want /", rec.Header().Get("Location"))
	}
}

// The attempt cookie is not signed: whoever holds a session can write one.
// Without the password — without an attempt the server recorded — it links
// nothing.
func TestOIDCLinkWithAHandMadeAttemptCookieLinksNothing(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "attacker", Email: "attacker@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h) // the victim's session, stolen
	var me struct{ ID string }
	if rec := request(h, "GET", "/api/auth/me", "", nil, session); json.Unmarshal(rec.Body.Bytes(), &me) != nil || me.ID == "" {
		t.Fatalf("me = %s", rec.Body.String())
	}
	// The attacker logs in at the provider with secrets of their own choice;
	// the provider (the fake) accepts the code for exactly those.
	idp.nonce, idp.verifier = "nonce-of-my-choice", "verifier-of-my-choice"
	forge := func(link string) *http.Cookie {
		raw, err := json.Marshal(map[string]string{"p": "idp", "s": "state-of-my-choice", "n": idp.nonce, "v": idp.verifier, "l": link})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: "archivist_oidc", Value: base64.RawURLEncoding.EncodeToString(raw)}
	}
	finish := func(attempt *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+url.Values{"state": {"state-of-my-choice"}, "code": {"good"}}.Encode(), nil)
		req.AddCookie(attempt)
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := finish(forge(me.ID)); rec.Header().Get("Location") != "/account?link_error=expired" {
		t.Errorf("hand-made link attempt = %d %q; want link_error=expired", rec.Code, rec.Header().Get("Location"))
	}
	if got := logins(t, h, session); len(got.Logins) != 0 {
		t.Fatalf("a hand-made attempt cookie linked a login: %+v", got)
	}
	// Nor does it ride on a real attempt the owner confirmed for another state.
	startLink(t, h, session)
	idp.nonce, idp.verifier = "nonce-of-my-choice", "verifier-of-my-choice"
	if rec := finish(forge(me.ID)); rec.Header().Get("Location") != "/account?link_error=expired" {
		t.Errorf("hand-made attempt beside a real one = %q; want link_error=expired", rec.Header().Get("Location"))
	}
	if got := logins(t, h, session); len(got.Logins) != 0 {
		t.Fatalf("a hand-made attempt cookie linked a login: %+v", got)
	}
}

// A confirmed attempt links once.
func TestOIDCLinkAttemptIsSingleUse(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h)
	attempt, state := startLink(t, h, session)
	replay := func() string {
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+url.Values{"state": {state}, "code": {"good"}}.Encode(), nil)
		req.AddCookie(attempt)
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Header().Get("Location")
	}
	if loc := replay(); loc != "/account?linked=idp" {
		t.Fatalf("link callback = %q", loc)
	}
	idp.claims.Subject = "s2" // what a replay would link now
	if loc := replay(); loc != "/account?link_error=expired" {
		t.Errorf("the same attempt again = %q; want link_error=expired", loc)
	}
	if got := logins(t, h, session); len(got.Logins) != 1 || got.Logins[0].Subject != "s1" {
		t.Errorf("logins = %+v; want only s1", got)
	}
}

func TestOIDCLinkIdentityOfAnotherAccount(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "owner@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, true)
	// The identity's owner: created by a provider login.
	attempt, state := startLogin(t, h)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") != "/" {
		t.Fatalf("owner login = %q", rec.Header().Get("Location"))
	}
	session := signup(t, h) // me@x.com
	attempt, state = startLink(t, h, session)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+url.Values{"state": {state}, "code": {"good"}}.Encode(), nil)
	req.AddCookie(attempt)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "/account?link_error=identity_taken" {
		t.Errorf("linking another account's identity = %q; want link_error=identity_taken", rec.Header().Get("Location"))
	}
}

func TestOIDCLinkRefusedByProvider(t *testing.T) {
	h := oidcHandler(t, &fakeIDP{}, false)
	session := signup(t, h)
	attempt, _ := startLink(t, h, session)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?error=access_denied", nil)
	req.AddCookie(attempt)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "/account?link_error=denied" {
		t.Errorf("refused link = %q; want link_error=denied", rec.Header().Get("Location"))
	}
}

// Cancelling at the provider uses the confirmation up: the attempt cannot be
// finished afterwards by going to the provider once more.
func TestOIDCLinkCancelledAtTheProviderCannotBeFinishedLater(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h)
	attempt, state := startLink(t, h, session)
	call := func(query url.Values) string {
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+query.Encode(), nil)
		req.AddCookie(attempt)
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Header().Get("Location")
	}
	if loc := call(url.Values{"state": {state}, "error": {"access_denied"}}); loc != "/account?link_error=denied" {
		t.Fatalf("cancelled link = %q", loc)
	}
	if loc := call(url.Values{"state": {state}, "code": {"good"}}); loc != "/account?link_error=expired" {
		t.Errorf("the cancelled attempt, finished later = %q; want link_error=expired", loc)
	}
	if got := logins(t, h, session); len(got.Logins) != 0 {
		t.Errorf("logins = %+v; want none", got)
	}
}

// linkIDP links the provider's identity to the session's account.
func linkIDP(t *testing.T, h http.Handler, session *http.Cookie) {
	t.Helper()
	attempt, state := startLink(t, h, session)
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/auth/oidc/idp/callback?"+url.Values{"state": {state}, "code": {"good"}}.Encode(), nil)
	req.AddCookie(attempt)
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Location") != "/account?linked=idp" {
		t.Fatalf("link callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

type loginsBody struct {
	Logins []struct {
		Provider     string    `json:"provider"`
		ProviderName string    `json:"provider_name"`
		Subject      string    `json:"subject"`
		Email        string    `json:"email"`
		LinkedAt     time.Time `json:"linked_at"`
	} `json:"logins"`
}

func logins(t *testing.T, h http.Handler, session *http.Cookie) loginsBody {
	t.Helper()
	rec := request(h, "GET", "/api/auth/logins", "", nil, session)
	var body loginsBody
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Logins == nil {
		t.Fatalf("logins = %d: %s", rec.Code, rec.Body.String())
	}
	return body
}

func TestLinkedLoginsAreListedAndRemoved(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@idp.example", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h) // me@x.com, password123

	if rec := request(h, "GET", "/api/auth/logins", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("logins without a session = %d; want 401", rec.Code)
	}
	if got := logins(t, h, session); len(got.Logins) != 0 {
		t.Errorf("logins before linking = %+v", got)
	}
	linkIDP(t, h, session)
	got := logins(t, h, session)
	if len(got.Logins) != 1 || got.Logins[0].Provider != "idp" || got.Logins[0].ProviderName != "Example IdP" ||
		got.Logins[0].Subject != "s1" || got.Logins[0].Email != "me@idp.example" || got.Logins[0].LinkedAt.IsZero() {
		t.Fatalf("logins after linking = %+v", got)
	}
	// The provider now opens the account: that session is the one to evict.
	attempt, state := startLogin(t, h)
	rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode())
	viaProvider := cookieNamed(rec, rest.CookieName)
	if rec.Header().Get("Location") != "/" || viaProvider == nil || !signedIn(h, viaProvider) {
		t.Fatalf("provider login = %q, cookie %v", rec.Header().Get("Location"), viaProvider)
	}

	const unlink = "/api/auth/logins/unlink"
	if rec := request(h, "POST", unlink, `{"provider":"idp","subject":"s1","password":"password123"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("unlink without a session = %d; want 401", rec.Code)
	}
	if rec := request(h, "POST", unlink, `{"provider":"idp","subject":"s1","password":"password123"}`, map[string]string{"Sec-Fetch-Site": "cross-site"}, session); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site unlink = %d; want 403", rec.Code)
	}
	for _, body := range []string{`{"provider":"idp","subject":"s1"}`, `{"provider":"idp","subject":"s1","password":"wrong-password"}`} {
		if rec := request(h, "POST", unlink, body, nil, session); rec.Code != http.StatusForbidden {
			t.Errorf("unlink with body %s = %d; want 403", body, rec.Code)
		}
	}
	if len(logins(t, h, session).Logins) != 1 || !signedIn(h, viaProvider) {
		t.Fatal("a refused unlink changed something")
	}

	rec = request(h, "POST", unlink, `{"provider":"idp","subject":"s1","password":"password123"}`, nil, session)
	fresh := cookieNamed(rec, rest.CookieName)
	if rec.Code != http.StatusOK || fresh == nil || fresh.Value == "" || fresh.Value == session.Value {
		t.Fatalf("unlink = %d: %s (cookie %v)", rec.Code, rec.Body.String(), fresh)
	}
	if signedIn(h, viaProvider) || signedIn(h, session) {
		t.Error("unlinking left an older session alive")
	}
	if !signedIn(h, fresh) {
		t.Fatal("the session the unlink answered with is not live")
	}
	if got := logins(t, h, fresh); len(got.Logins) != 0 {
		t.Errorf("logins after unlinking = %+v", got)
	}
	// The provider no longer opens the account.
	attempt, state = startLogin(t, h)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") == "/" || cookieNamed(rec, rest.CookieName) != nil {
		t.Errorf("provider login after unlinking = %q, session cookie %v", rec.Header().Get("Location"), cookieNamed(rec, rest.CookieName))
	}
}

func TestLinkedLoginsOfAnotherAccountAreOutOfReach(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "owner@x.com", EmailVerified: true}}
	h := oidcHandler(t, idp, true)
	attempt, state := startLogin(t, h) // owner@x.com, created by the provider
	owner := cookieNamed(callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()), rest.CookieName)
	if owner == nil {
		t.Fatal("no owner session")
	}
	me := signup(t, h) // me@x.com
	if got := logins(t, h, me); len(got.Logins) != 0 {
		t.Errorf("another account's logins are listed: %+v", got)
	}
	// Unlinking is idempotent and tells nothing: a login of another account
	// and one that does not exist are answered alike, and neither is touched.
	for _, subject := range []string{"s1", "no-such-login"} {
		rec := request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"`+subject+`","password":"password123"}`, nil, me)
		fresh := cookieNamed(rec, rest.CookieName)
		if rec.Code != http.StatusOK || fresh == nil || !signedIn(h, fresh) || signedIn(h, me) {
			t.Fatalf("unlinking %q, not mine = %d %s; want 200 and a replaced session", subject, rec.Code, rec.Body.String())
		}
		me = fresh
	}
	if got := logins(t, h, owner); len(got.Logins) != 1 || !signedIn(h, owner) {
		t.Errorf("the owner's login or session was touched: %+v", got)
	}
	// The owner still logs in through it.
	attempt, state = startLogin(t, h)
	if rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode()); rec.Header().Get("Location") != "/" {
		t.Errorf("the owner's provider login afterwards = %q; want /", rec.Header().Get("Location"))
	}
}

func TestPasswordlessAccountConfirmsWithARecentLogin(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "sso@x.com", EmailVerified: true}}
	deps := newDeps(t)
	now := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)
	deps.Clock = func() time.Time { return now }
	deps.OIDC = []app.OIDCProviderConfig{{ID: "idp", Name: "Example IdP", Provider: idp, AutoSignup: true}}
	h := rest.New(app.New(deps), false).Handler()

	// login goes through path (the start URL); the provider reports that the
	// person authenticated there at authTime.
	login := func(path string, authTime time.Time) *http.Cookie {
		t.Helper()
		idp.claims.AuthTime = authTime
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), "GET", path, nil))
		loc, err := url.Parse(rec.Header().Get("Location"))
		attempt := cookieNamed(rec, "archivist_oidc")
		if rec.Code != http.StatusFound || err != nil || attempt == nil {
			t.Fatalf("start %s = %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
		c := cookieNamed(callback(h, attempt, url.Values{"state": {loc.Query().Get("state")}, "code": {"good"}}.Encode()), rest.CookieName)
		if c == nil {
			t.Fatal("no session after the provider login")
		}
		return c
	}
	changes := map[string]struct{ path, body string }{
		"set a password": {"/api/auth/password", `{"current":"","new":"a-first-password"}`},
		"delete":         {"/api/auth/delete", `{"password":""}`},
		"link":           {"/api/auth/oidc/idp/link", `{"password":""}`},
		"unlink":         {"/api/auth/logins/unlink", `{"provider":"idp","subject":"s1","password":""}`},
	}
	client := 0
	refused := func(when string, session *http.Cookie) {
		t.Helper()
		for name, call := range changes {
			client++ // another client address each time: the per-IP limit is not the subject
			rec := request(h, "POST", call.path, call.body, map[string]string{"RemoteAddr": fmt.Sprintf("198.51.100.%d:1", client)}, session)
			var body struct{ Code string }
			if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Code != "reauth_required" {
				t.Errorf("%s, %s = %d %s; want 403 reauth_required", when, name, rec.Code, rec.Body.String())
			}
		}
		if !signedIn(h, session) || len(logins(t, h, session).Logins) != 1 {
			t.Fatalf("%s: a refused change had an effect", when)
		}
	}

	const start = "/api/auth/oidc/idp/start"
	// The provider's own session let the person through: it authenticated
	// them an hour ago. A new session here proves nothing.
	session := login(start, now.Add(-time.Hour))
	if idp.fresh {
		t.Error("an ordinary login asked the provider for a fresh one")
	}
	refused("after a silent provider login", session)

	// "Log in again": the page sends the browser to ?fresh=1, the provider
	// is asked to authenticate anew and says when it did.
	session = login(start+"?fresh=1", now)
	if !idp.fresh {
		t.Fatal("?fresh=1 did not ask the provider for a fresh login")
	}
	// The only login cannot be removed…
	if rec := request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"s1"}`, nil, session); rec.Code != http.StatusConflict {
		t.Errorf("unlinking the only login = %d; want 409", rec.Code)
	}
	// …and the confirmation lasts 10 minutes, not as long as the session.
	now = now.Add(app.ReauthWindow + time.Second)
	refused("after the window", session)

	session = login(start+"?fresh=1", now)
	rec := request(h, "POST", "/api/auth/password", `{"new":"a-first-password"}`, nil, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("setting the first password after a fresh login = %d: %s", rec.Code, rec.Body.String())
	}
	session = cookieNamed(rec, rest.CookieName)
	// From here on the password confirms, not the login's age. (Another
	// client address: the route's per-IP limit is not the subject.)
	elsewhere := map[string]string{"RemoteAddr": "192.0.2.51:1"}
	if rec := request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"s1"}`, elsewhere, session); rec.Code != http.StatusForbidden {
		t.Errorf("unlink without the new password = %d; want 403", rec.Code)
	}
	if rec := request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"s1","password":"a-first-password"}`, elsewhere, session); rec.Code != http.StatusOK {
		t.Errorf("unlink with the password = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthOptionsTellTheLoginPageWhatToOffer(t *testing.T) {
	for _, closed := range []bool{false, true} {
		deps := newDeps(t)
		deps.SignupDisabled = closed
		deps.OIDC = []app.OIDCProviderConfig{{ID: "idp", Name: "Example IdP", Provider: &fakeIDP{}}}
		h := rest.New(app.New(deps), false).Handler()
		rec := request(h, "GET", "/api/auth/options", "", nil)
		var got struct {
			Signup    bool
			Providers []struct{ ID, Name string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != 200 || err != nil {
			t.Fatalf("options = %d %s", rec.Code, rec.Body.String())
		}
		if got.Signup == closed || len(got.Providers) != 1 || got.Providers[0].ID != "idp" {
			t.Errorf("signup closed %v: options = %+v", closed, got)
		}
	}
}
