package rest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/crypto"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

// twoFactorServer is a handler whose clock the test moves, so that it can
// compute the codes an authenticator would show.
type twoFactorServer struct {
	h   http.Handler
	now time.Time
}

func newTwoFactorServer(t *testing.T) *twoFactorServer {
	t.Helper()
	s := &twoFactorServer{now: time.Now().UTC().Truncate(time.Second)}
	deps := newDeps(t)
	deps.Clock = func() time.Time { return s.now }
	s.h = rest.New(app.New(deps), false).Handler()
	return s
}

func (s *twoFactorServer) code(t *testing.T, secret string) string {
	t.Helper()
	c, err := crypto.TOTP{}.Code(secret, s.now.Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return v
}

type twoFactorStatus struct {
	Available     bool    `json:"available"`
	Enabled       bool    `json:"enabled"`
	EnabledAt     *string `json:"enabled_at"`
	RecoveryCodes int     `json:"recovery_codes"`
}

type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func TestTwoFactorOverHTTP(t *testing.T) {
	s := newTwoFactorServer(t)
	session := signup(t, s.h) // me@x.com / password123

	for _, route := range []string{"GET /api/auth/two-factor", "POST /api/auth/two-factor/setup", "POST /api/auth/two-factor/enable", "POST /api/auth/two-factor/cancel", "POST /api/auth/two-factor/disable", "POST /api/auth/two-factor/recovery-codes"} {
		method, path, _ := strings.Cut(route, " ")
		if rec := request(s.h, method, path, `{}`, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d; want 401", route, rec.Code)
		}
	}
	rec := request(s.h, "GET", "/api/auth/two-factor", "", nil, session)
	if st := decodeBody[twoFactorStatus](t, rec); rec.Code != 200 || !st.Available || st.Enabled || st.EnabledAt != nil {
		t.Fatalf("status of a new account = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("Cache-Control = %q; want no-store", rec.Header().Get("Cache-Control"))
	}

	if rec := request(s.h, "POST", "/api/auth/two-factor/setup", `{"password":"wrong-password"}`, nil, session); rec.Code != http.StatusForbidden {
		t.Fatalf("setup with a wrong password = %d %s; want 403", rec.Code, rec.Body.String())
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/enable", `{"code":"123456"}`, nil, session); rec.Code != http.StatusConflict {
		t.Fatalf("enable without a setup = %d %s; want 409", rec.Code, rec.Body.String())
	}
	// A setup that is cancelled is gone; the next one has another secret.
	rec = request(s.h, "POST", "/api/auth/two-factor/setup", `{"password":"password123"}`, nil, session)
	dropped := decodeBody[struct{ Secret string }](t, rec).Secret
	if rec := request(s.h, "POST", "/api/auth/two-factor/cancel", `{}`, nil, session); rec.Code != 200 {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/enable", fmt.Sprintf(`{"code":%q}`, s.code(t, dropped)), nil, session); rec.Code != http.StatusConflict {
		t.Fatalf("enable after cancel = %d %s; want 409", rec.Code, rec.Body.String())
	}
	rec = request(s.h, "POST", "/api/auth/two-factor/setup", `{"password":"password123"}`, nil, session)
	setup := decodeBody[struct{ Secret, URI string }](t, rec)
	if rec.Code != 200 || setup.Secret == "" || !strings.HasPrefix(setup.URI, "otpauth://totp/Archivist:me@x.com?") {
		t.Fatalf("setup = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(s.h, "POST", "/api/auth/two-factor/enable", `{"code":"abc"}`, nil, session)
	if e := decodeBody[errorBody](t, rec); rec.Code != http.StatusForbidden || e.Code != "second_factor_invalid" {
		t.Fatalf("enable with a wrong code = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(s.h, "POST", "/api/auth/two-factor/enable", fmt.Sprintf(`{"code":%q}`, s.code(t, setup.Secret)), nil, session)
	enabled := decodeBody[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, rec)
	if rec.Code != 200 || len(enabled.RecoveryCodes) != app.RecoveryCodeCount {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(s.h, "GET", "/api/auth/two-factor", "", nil, session)
	if st := decodeBody[twoFactorStatus](t, rec); !st.Enabled || st.EnabledAt == nil || st.RecoveryCodes != app.RecoveryCodeCount {
		t.Fatalf("status after enabling = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), setup.Secret) {
		t.Error("the status carries the secret")
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/setup", `{"password":"password123"}`, nil, session); rec.Code != http.StatusConflict {
		t.Errorf("setup while enabled = %d; want 409", rec.Code)
	}

	// The login: password alone is told to bring a code, and gets no session.
	// (Each from another address: the route's per-IP limit is not the subject.)
	logins := 0
	login := func(extra string) *httptest.ResponseRecorder {
		logins++
		from := map[string]string{"RemoteAddr": fmt.Sprintf("198.51.100.%d:4000", logins)}
		return request(s.h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"password123"`+extra+`}`, from)
	}
	rec = login("")
	if e := decodeBody[errorBody](t, rec); rec.Code != http.StatusUnauthorized || e.Code != "second_factor_required" || cookieNamed(rec, rest.CookieName) != nil {
		t.Fatalf("login without a code = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(s.h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"wrong-password","code":"123456"}`, map[string]string{"RemoteAddr": "198.51.100.200:4000"})
	if e := decodeBody[errorBody](t, rec); rec.Code != http.StatusUnauthorized || e.Code != "" {
		t.Fatalf("wrong password with a code = %d %s; want the plain 401", rec.Code, rec.Body.String())
	}
	s.now = s.now.Add(app.TOTPStep)
	rec = login(`,"code":"000000"`)
	if s.code(t, setup.Secret) != "000000" {
		if e := decodeBody[errorBody](t, rec); rec.Code != http.StatusUnauthorized || e.Code != "second_factor_invalid" || cookieNamed(rec, rest.CookieName) != nil {
			t.Fatalf("login with a wrong code = %d %s", rec.Code, rec.Body.String())
		}
	}
	s.now = s.now.Add(app.TOTPStep)
	rec = login(fmt.Sprintf(`,"code":%q`, s.code(t, setup.Secret)))
	if rec.Code != 200 || cookieNamed(rec, rest.CookieName) == nil {
		t.Fatalf("login with the code = %d %s", rec.Code, rec.Body.String())
	}
	rec = login(fmt.Sprintf(`,"code":%q`, enabled.RecoveryCodes[0]))
	fresh := cookieNamed(rec, rest.CookieName)
	if rec.Code != 200 || fresh == nil {
		t.Fatalf("login with a recovery code = %d %s", rec.Code, rec.Body.String())
	}

	// New recovery codes, then off — each asks for the password.
	elsewhere := map[string]string{"RemoteAddr": "198.51.100.250:4000"}
	if rec := request(s.h, "POST", "/api/auth/two-factor/recovery-codes", `{"password":"wrong-password"}`, elsewhere, fresh); rec.Code != http.StatusForbidden {
		t.Errorf("new codes with a wrong password = %d; want 403", rec.Code)
	}
	rec = request(s.h, "POST", "/api/auth/two-factor/recovery-codes", `{"password":"password123"}`, elsewhere, fresh)
	if got := decodeBody[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, rec); rec.Code != 200 || len(got.RecoveryCodes) != app.RecoveryCodeCount || got.RecoveryCodes[0] == enabled.RecoveryCodes[0] {
		t.Fatalf("new codes = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/disable", `{"password":"wrong-password"}`, elsewhere, fresh); rec.Code != http.StatusForbidden {
		t.Errorf("disable with a wrong password = %d; want 403", rec.Code)
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/disable", `{"password":"password123"}`, elsewhere, fresh); rec.Code != 200 {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body.String())
	}
	if rec := login(""); rec.Code != 200 {
		t.Fatalf("login after disabling = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(s.h, "POST", "/api/auth/two-factor/recovery-codes", `{"password":"password123"}`, elsewhere, fresh); rec.Code != http.StatusConflict {
		t.Errorf("new codes while off = %d; want 409", rec.Code)
	}
	got := actions(activity(t, s.h, fresh))
	for _, want := range []string{app.AuditTwoFactorEnabled, app.AuditRecoveryCodeUsed, app.AuditRecoveryCodesReplaced, app.AuditTwoFactorDisabled} {
		if !strings.Contains(strings.Join(got, " "), want) {
			t.Errorf("activity = %v; want %s in it", got, want)
		}
	}
}

func TestTooManyWrongCodesAre429(t *testing.T) {
	s := newTwoFactorServer(t)
	session := signup(t, s.h)
	rec := request(s.h, "POST", "/api/auth/two-factor/setup", `{"password":"password123"}`, nil, session)
	secret := decodeBody[struct{ Secret string }](t, rec).Secret
	if rec := request(s.h, "POST", "/api/auth/two-factor/enable", fmt.Sprintf(`{"code":%q}`, s.code(t, secret)), nil, session); rec.Code != 200 {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body.String())
	}
	s.now = s.now.Add(app.TOTPStep)
	// Each from another address: the route's per-IP limit is not what is tested.
	from := func(i int) map[string]string {
		return map[string]string{"RemoteAddr": fmt.Sprintf("203.0.113.%d:4000", i+1)}
	}
	for i := range app.MaxSecondFactorFailures {
		rec := request(s.h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"password123","code":"aaaaa-aaaaa"}`, from(i))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d = %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec = request(s.h, "POST", "/api/auth/login", fmt.Sprintf(`{"email":"me@x.com","password":"password123","code":%q}`, s.code(t, secret)), from(50))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || cookieNamed(rec, rest.CookieName) != nil {
		t.Fatalf("the right code after the budget = %d %s (Retry-After %q); want 429", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
}
