package rest_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/rest"
)

type sessionsBody struct {
	Sessions []struct {
		ID         string    `json:"id"`
		Client     string    `json:"client"`
		CreatedAt  time.Time `json:"created_at"`
		LastSeenAt time.Time `json:"last_seen_at"`
		Current    bool      `json:"current"`
	} `json:"sessions"`
}

func sessions(t *testing.T, h http.Handler, session *http.Cookie) sessionsBody {
	t.Helper()
	rec := request(h, "GET", "/api/auth/sessions", "", nil, session)
	var body sessionsBody
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("GET /api/auth/sessions = %d %s", rec.Code, rec.Body.String())
	}
	// Neither the token nor anything named like a hash goes over the wire.
	if raw := rec.Body.String(); strings.Contains(raw, session.Value) || strings.Contains(raw, "hash") || strings.Contains(raw, "user_id") {
		t.Fatalf("the session list leaks: %s", raw)
	}
	return body
}

// logInAs logs in from a browser calling itself agent and returns its cookie.
func logInAs(t *testing.T, h http.Handler, agent string) *http.Cookie {
	t.Helper()
	rec := request(h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"password123"}`, map[string]string{"User-Agent": agent})
	c := cookieNamed(rec, rest.CookieName)
	if rec.Code != http.StatusOK || c == nil {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	return c
}

func TestSessionsAreListedAndRevoked(t *testing.T) {
	h := newHandler(t)
	laptop := signup(t, h) // me@x.com
	phone := logInAs(t, h, "Phone/1.0")
	tablet := logInAs(t, h, "Tablet/2.0\x01")

	for _, path := range []string{"/api/auth/sessions/revoke", "/api/auth/sessions/revoke-others"} {
		if rec := request(h, "POST", path, `{"id":"x"}`, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d; want 401", path, rec.Code)
		}
		if rec := request(h, "POST", path, `{"id":"x"}`, map[string]string{"Sec-Fetch-Site": "cross-site"}, laptop); rec.Code != http.StatusForbidden {
			t.Errorf("cross-site %s = %d; want 403", path, rec.Code)
		}
	}
	if rec := request(h, "GET", "/api/auth/sessions", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("the list without a session = %d; want 401", rec.Code)
	}

	got := sessions(t, h, phone)
	if len(got.Sessions) != 3 {
		t.Fatalf("sessions = %+v; want three", got)
	}
	ids := map[string]string{} // client → id
	for _, s := range got.Sessions {
		if s.ID == "" || s.CreatedAt.IsZero() || s.LastSeenAt.IsZero() {
			t.Errorf("incomplete session %+v", s)
		}
		if s.Current != (s.Client == "Phone/1.0") {
			t.Errorf("session %+v: the phone asked", s)
		}
		ids[s.Client] = s.ID
	}
	if ids["Tablet/2.0"] == "" {
		t.Fatalf("the tablet's label was not cleaned: %+v", got)
	}

	if rec := request(h, "POST", "/api/auth/sessions/revoke", `{"id":"`+ids["Tablet/2.0"]+`"}`, nil, phone); rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body.String())
	}
	if signedIn(h, tablet) || !signedIn(h, phone) || !signedIn(h, laptop) {
		t.Fatal("revoking the tablet's session ended the wrong one, or none")
	}
	for _, id := range []string{ids["Tablet/2.0"], "no-such-session", ""} {
		if rec := request(h, "POST", "/api/auth/sessions/revoke", `{"id":"`+id+`"}`, nil, phone); rec.Code != http.StatusNotFound {
			t.Errorf("revoke %q = %d; want 404", id, rec.Code)
		}
	}

	rec := request(h, "POST", "/api/auth/sessions/revoke-others", "", nil, phone)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"revoked": 1`) {
		t.Fatalf("revoke-others = %d %s", rec.Code, rec.Body.String())
	}
	if signedIn(h, laptop) || !signedIn(h, phone) {
		t.Fatal("revoke-others ended the asking session or kept another")
	}
	last := sessions(t, h, phone)
	if len(last.Sessions) != 1 || !last.Sessions[0].Current {
		t.Fatalf("sessions afterwards = %+v", last)
	}
	// Ending the session that asks is a logout: the cookie goes too.
	rec = request(h, "POST", "/api/auth/sessions/revoke", `{"id":"`+last.Sessions[0].ID+`"}`, nil, phone)
	if c := cookieNamed(rec, rest.CookieName); rec.Code != http.StatusOK || c == nil || c.MaxAge >= 0 || signedIn(h, phone) {
		t.Errorf("revoking the asking session = %d, cookie %+v; want 200 and the cookie cleared", rec.Code, c)
	}
}

func TestSessionsOfAnotherAccountAreOutOfReach(t *testing.T) {
	h := newHandler(t)
	me := signup(t, h) // me@x.com
	rec := request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, nil)
	other := cookieNamed(rec, rest.CookieName)
	if other == nil {
		t.Fatalf("second signup = %d %s", rec.Code, rec.Body.String())
	}
	theirs := sessions(t, h, other)
	if mine := sessions(t, h, me); len(mine.Sessions) != 1 || len(theirs.Sessions) != 1 || mine.Sessions[0].ID == theirs.Sessions[0].ID {
		t.Fatalf("each account should see its one session: %+v / %+v", mine, theirs)
	}
	if rec := request(h, "POST", "/api/auth/sessions/revoke", `{"id":"`+theirs.Sessions[0].ID+`"}`, nil, me); rec.Code != http.StatusNotFound {
		t.Errorf("revoking another account's session = %d; want 404", rec.Code)
	}
	if rec := request(h, "POST", "/api/auth/sessions/revoke-others", "", nil, me); rec.Code != http.StatusOK {
		t.Errorf("revoke-others = %d", rec.Code)
	}
	if !signedIn(h, other) || !signedIn(h, me) {
		t.Error("a session of the other account, or the asking one, was ended")
	}
}
