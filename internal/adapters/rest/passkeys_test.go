package rest_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/adapters/webauthn"
	"github.com/johnnycube/archivist/internal/adapters/webauthn/webauthntest"
	"github.com/johnnycube/archivist/internal/app"
)

const passkeyOrigin = "https://archive.example.com"

type ceremonyBody struct {
	Ceremony string          `json:"ceremony"`
	Options  json.RawMessage `json:"options"`
}

type passkeysBody struct {
	Available bool `json:"available"`
	Passkeys  []struct {
		ID         string  `json:"id"`
		Name       string  `json:"name"`
		CreatedAt  string  `json:"created_at"`
		LastUsedAt *string `json:"last_used_at"`
	} `json:"passkeys"`
}

// passkeyServer is a handler over one memory store with passkeys on. Every
// request comes from its own address: the per-IP limit of the auth routes is
// not what these tests are about.
type passkeyServer struct {
	t *testing.T
	h http.Handler
	a *app.App
	n int
}

func newPasskeyServer(t *testing.T) *passkeyServer {
	t.Helper()
	v, err := webauthn.New(passkeyOrigin, "Archivist")
	if err != nil {
		t.Fatal(err)
	}
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Audit, deps.Attempts = store.Users, store.Sessions, store.Audit, store.Attempts
	deps.Passkeys, deps.PasskeyVerifier = store.Passkeys, v
	a := app.New(deps)
	return &passkeyServer{t: t, h: rest.New(a, false).Handler(), a: a}
}

func (s *passkeyServer) do(method, url, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	s.n++
	return request(s.h, method, url, body, map[string]string{"RemoteAddr": "198.51.100." + strconv.Itoa(s.n%250+1) + ":1"}, cookies...)
}

func (s *passkeyServer) signup(email string) *http.Cookie {
	s.t.Helper()
	rec := s.do("POST", "/api/auth/signup", `{"email":"`+email+`","password":"password123"}`)
	c := cookieNamed(rec, rest.CookieName)
	if c == nil {
		s.t.Fatalf("signup = %d %s", rec.Code, rec.Body.String())
	}
	return c
}

func answer(ceremony, name string, response []byte) string {
	b, _ := json.Marshal(map[string]any{"ceremony": ceremony, "name": name, "response": json.RawMessage(response)})
	return string(b)
}

// add registers d for the session c.
func (s *passkeyServer) add(c *http.Cookie, d *webauthntest.Device, name string) *httptest.ResponseRecorder {
	s.t.Helper()
	rec := s.do("POST", "/api/auth/passkeys/options", `{"password":"password123"}`, c)
	if rec.Code != 200 {
		s.t.Fatalf("register options = %d %s", rec.Code, rec.Body.String())
	}
	start := decodeBody[ceremonyBody](s.t, rec)
	response, err := d.Create(start.Options)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.do("POST", "/api/auth/passkeys", answer(start.Ceremony, name, response), c)
}

// login logs in with d.
func (s *passkeyServer) login(d *webauthntest.Device, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	s.t.Helper()
	rec := s.do("POST", "/api/auth/passkey/login/options", "")
	if rec.Code != 200 {
		s.t.Fatalf("login options = %d %s", rec.Code, rec.Body.String())
	}
	start := decodeBody[ceremonyBody](s.t, rec)
	response, err := d.Get(start.Options)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.do("POST", "/api/auth/passkey/login", answer(start.Ceremony, "", response), cookies...)
}

func TestPasskeyRegistrationAndLogin(t *testing.T) {
	s := newPasskeyServer(t)
	if got := decodeBody[map[string]any](t, s.do("GET", "/api/auth/options", "")); got["passkeys"] != true {
		t.Fatalf("GET /api/auth/options = %v; want passkeys", got)
	}
	c := s.signup("me@x.com")
	list := decodeBody[passkeysBody](t, s.do("GET", "/api/auth/passkeys", "", c))
	if !list.Available || list.Passkeys == nil || len(list.Passkeys) != 0 {
		t.Fatalf("passkeys of a new account = %+v", list)
	}

	d := webauthntest.NewDevice(passkeyOrigin)
	rec := s.add(c, d, "Laptop")
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leak := range []string{"publicKey", "credential_id", "record", "user_id"} {
		if strings.Contains(body, leak) {
			t.Errorf("the passkey on the wire carries %q: %s", leak, body)
		}
	}
	list = decodeBody[passkeysBody](t, s.do("GET", "/api/auth/passkeys", "", c))
	if len(list.Passkeys) != 1 || list.Passkeys[0].Name != "Laptop" || list.Passkeys[0].LastUsedAt != nil || len(list.Passkeys[0].ID) != 36 {
		t.Fatalf("passkeys = %+v", list)
	}

	// Log in with it, from a browser that holds no session.
	rec = s.login(d)
	session := cookieNamed(rec, rest.CookieName)
	if rec.Code != 200 || session == nil || !strings.Contains(rec.Body.String(), `"me@x.com"`) {
		t.Fatalf("passkey login = %d %s", rec.Code, rec.Body.String())
	}
	if !signedIn(s.h, session) || session.Value == c.Value {
		t.Error("the passkey login did not start a session of its own")
	}
	list = decodeBody[passkeysBody](t, s.do("GET", "/api/auth/passkeys", "", session))
	if len(list.Passkeys) != 1 || list.Passkeys[0].LastUsedAt == nil {
		t.Errorf("after a login the passkey has no last use: %+v", list)
	}
	// A login replaces the session the browser held.
	rec = s.login(d, session)
	if next := cookieNamed(rec, rest.CookieName); rec.Code != 200 || next == nil || signedIn(s.h, session) || !signedIn(s.h, next) {
		t.Errorf("a second login = %d; the previous session must be gone", rec.Code)
	}

	// Remove it: with the password only, and then it logs nobody in.
	id := list.Passkeys[0].ID
	if rec := s.do("POST", "/api/auth/passkeys/remove", `{"id":"`+id+`","password":"wrong-password"}`, c); rec.Code != http.StatusForbidden {
		t.Errorf("remove with a wrong password = %d", rec.Code)
	}
	if rec := s.do("POST", "/api/auth/passkeys/remove", `{"id":"`+id+`","password":"password123"}`, c); rec.Code != 200 {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.do("POST", "/api/auth/passkeys/remove", `{"id":"`+id+`","password":"password123"}`, c); rec.Code != http.StatusNotFound {
		t.Errorf("remove again = %d; want 404", rec.Code)
	}
	if rec := s.login(d); rec.Code != http.StatusUnauthorized || cookieNamed(rec, rest.CookieName) != nil {
		t.Errorf("login with a removed passkey = %d", rec.Code)
	}
}

func TestPasskeyRefusals(t *testing.T) {
	s := newPasskeyServer(t)
	alice, bob := s.signup("alice@x.com"), s.signup("bob@x.com")
	d := webauthntest.NewDevice(passkeyOrigin)
	if rec := s.add(alice, d, "key"); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body.String())
	}
	aliceID := decodeBody[passkeysBody](t, s.do("GET", "/api/auth/passkeys", "", alice)).Passkeys[0].ID

	// Everything about an account's passkeys needs its session.
	for _, tc := range [][2]string{
		{"GET", "/api/auth/passkeys"},
		{"POST", "/api/auth/passkeys/options"},
		{"POST", "/api/auth/passkeys"},
		{"POST", "/api/auth/passkeys/remove"},
	} {
		if rec := s.do(tc[0], tc[1], `{}`); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session = %d; want 401", tc[0], tc[1], rec.Code)
		}
	}
	// A challenge needs the password.
	for _, body := range []string{`{}`, `{"password":"wrong-password"}`} {
		if rec := s.do("POST", "/api/auth/passkeys/options", body, alice); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "ceremony") {
			t.Errorf("options with %s = %d %s; want 403", body, rec.Code, rec.Body.String())
		}
	}
	// Bob can neither see nor remove alice's passkey, nor finish her ceremony.
	if list := decodeBody[passkeysBody](t, s.do("GET", "/api/auth/passkeys", "", bob)); len(list.Passkeys) != 0 {
		t.Errorf("bob sees %+v", list.Passkeys)
	}
	if rec := s.do("POST", "/api/auth/passkeys/remove", `{"id":"`+aliceID+`","password":"password123"}`, bob); rec.Code != http.StatusNotFound {
		t.Errorf("bob removing alice's passkey = %d; want 404", rec.Code)
	}
	start := decodeBody[ceremonyBody](t, s.do("POST", "/api/auth/passkeys/options", `{"password":"password123"}`, alice))
	second := webauthntest.NewDevice(passkeyOrigin)
	created, _ := second.Create(start.Options)
	if rec := s.do("POST", "/api/auth/passkeys", answer(start.Ceremony, "stolen", created), bob); rec.Code != http.StatusConflict {
		t.Errorf("bob finishing alice's ceremony = %d %s; want 409", rec.Code, rec.Body.String())
	}
	// It was used up by that: alice starts again.
	if rec := s.do("POST", "/api/auth/passkeys", answer(start.Ceremony, "mine", created), alice); rec.Code != http.StatusConflict {
		t.Errorf("a ceremony answered twice = %d; want 409", rec.Code)
	}
	// The same authenticator twice.
	if rec := s.add(alice, d, "again"); rec.Code != http.StatusConflict {
		t.Errorf("a registered passkey again = %d %s; want 409", rec.Code, rec.Body.String())
	}
	// A bad name, a response that is none, an answer from another site.
	if rec := s.add(alice, webauthntest.NewDevice(passkeyOrigin), strings.Repeat("x", 101)); rec.Code != http.StatusBadRequest {
		t.Errorf("a long name = %d; want 400", rec.Code)
	}
	start = decodeBody[ceremonyBody](t, s.do("POST", "/api/auth/passkeys/options", `{"password":"password123"}`, alice))
	if rec := s.do("POST", "/api/auth/passkeys", answer(start.Ceremony, "x", []byte(`{"id":"nonsense"}`)), alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a response that is none = %d %s; want 400", rec.Code, rec.Body.String())
	}
	phish := webauthntest.NewDevice("https://evil.example")
	phish.RPID = "archive.example.com"
	if rec := s.add(alice, phish, "x"); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "evil") {
		t.Errorf("a registration from another origin = %d %s; want a bare 400", rec.Code, rec.Body.String())
	}

	// Logins that are none: one answer for all of them, and no session.
	stranger := webauthntest.NewDevice(passkeyOrigin)
	elsewhere := d.Clone()
	elsewhere.Origin = "https://evil.example"
	for what, dev := range map[string]*webauthntest.Device{"an unknown passkey": stranger, "an answer from another site": elsewhere} {
		rec := s.login(dev)
		if rec.Code != http.StatusUnauthorized || cookieNamed(rec, rest.CookieName) != nil || !strings.Contains(rec.Body.String(), "not known here") {
			t.Errorf("%s = %d %s; want 401", what, rec.Code, rec.Body.String())
		}
	}
	for _, body := range []string{`{}`, `{"ceremony":"nope","response":{}}`, `not json`} {
		rec := s.do("POST", "/api/auth/passkey/login", body)
		if rec.Code != http.StatusConflict && rec.Code != http.StatusBadRequest {
			t.Errorf("login with %s = %d; want 409 or 400", body, rec.Code)
		}
		if cookieNamed(rec, rest.CookieName) != nil {
			t.Errorf("login with %s set a session", body)
		}
	}
	// The activity log knows what happened.
	if body := s.do("GET", "/api/auth/activity", "", alice).Body.String(); !strings.Contains(body, "passkey_added") {
		t.Errorf("alice's activity = %s", body)
	}
}

func TestPasskeysOffOnAServerWithoutAVerifier(t *testing.T) {
	h := newHandler(t)
	c := signup(t, h)
	if got := decodeBody[map[string]any](t, request(h, "GET", "/api/auth/options", "", nil)); got["passkeys"] != false {
		t.Errorf("a server without a verifier offers passkeys: %v", got)
	}
	if list := decodeBody[passkeysBody](t, request(h, "GET", "/api/auth/passkeys", "", nil, c)); list.Available || len(list.Passkeys) != 0 {
		t.Errorf("passkeys = %+v", list)
	}
	for i, path := range []string{"/api/auth/passkey/login/options", "/api/auth/passkey/login"} {
		if rec := request(h, "POST", path, `{}`, map[string]string{"RemoteAddr": "198.51.100." + strconv.Itoa(i+1) + ":1"}); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d; want 404", path, rec.Code)
		}
	}
	if rec := request(h, "POST", "/api/auth/passkeys/options", `{"password":"password123"}`, map[string]string{"RemoteAddr": "198.51.100.9:1"}, c); rec.Code != http.StatusNotFound {
		t.Errorf("register options = %d; want 404", rec.Code)
	}
}
