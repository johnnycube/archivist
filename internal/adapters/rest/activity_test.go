package rest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

type activityBody struct {
	Activity []struct {
		At     string `json:"at"`
		Action string `json:"action"`
		Detail string `json:"detail"`
		IP     string `json:"ip"`
		Client string `json:"client"`
	} `json:"activity"`
}

func activity(t *testing.T, h http.Handler, session *http.Cookie) activityBody {
	t.Helper()
	rec := request(h, "GET", "/api/auth/activity", "", nil, session)
	var body activityBody
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("GET /api/auth/activity = %d %s", rec.Code, rec.Body.String())
	}
	return body
}

func actions(b activityBody) []string {
	out := make([]string, 0, len(b.Activity))
	for _, e := range b.Activity {
		out = append(out, e.Action)
	}
	return out
}

func TestActivityRecordsWhatHappenedToTheAccount(t *testing.T) {
	h := newHandler(t)
	signup(t, h) // me@x.com
	if rec := request(h, "GET", "/api/auth/activity", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("activity without a session = %d; want 401", rec.Code)
	}

	// A wrong password is no entry; a login is one, with where it came from.
	hdr := map[string]string{"User-Agent": "Phone/1.0\x07", "RemoteAddr": "203.0.113.9:4000"}
	if rec := request(h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"wrong-password"}`, hdr); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d", rec.Code)
	}
	rec := request(h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"password123"}`, hdr)
	phone := cookieNamed(rec, rest.CookieName)
	if phone == nil {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(h, "POST", "/api/auth/password", `{"current":"password123","new":"another-password-1"}`, nil, phone)
	phone = cookieNamed(rec, rest.CookieName)
	if rec.Code != http.StatusOK || phone == nil {
		t.Fatalf("password change = %d %s", rec.Code, rec.Body.String())
	}
	laptop := cookieNamed(request(h, "POST", "/api/auth/login", `{"email":"me@x.com","password":"another-password-1"}`, nil), rest.CookieName)
	if rec := request(h, "POST", "/api/auth/sessions/revoke-others", "", nil, laptop); rec.Code != http.StatusOK {
		t.Fatalf("revoke-others = %d", rec.Code)
	}

	got := activity(t, h, laptop)
	want := []string{"other_sessions_revoked", "logged_in", "password_changed", "logged_in", "signed_up"}
	if a := actions(got); len(a) != len(want) {
		t.Fatalf("activity = %v; want %v", a, want)
	}
	for i, w := range want {
		if got.Activity[i].Action != w || got.Activity[i].At == "" {
			t.Errorf("entry %d = %+v; want %s", i, got.Activity[i], w)
		}
	}
	if e := got.Activity[3]; e.IP != "203.0.113.9" || e.Client != "Phone/1.0" {
		t.Errorf("the phone's login = %+v; want its address and its cleaned User-Agent", e)
	}

	// Another account sees its own activity only.
	rec = request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, nil)
	other := cookieNamed(rec, rest.CookieName)
	if a := actions(activity(t, h, other)); len(a) != 1 || a[0] != "signed_up" {
		t.Errorf("another account's activity = %v; want its signup only", a)
	}
}

func TestActivityRecordsProviderLogins(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@idp.example", EmailVerified: true}}
	h := oidcHandler(t, idp, false)
	session := signup(t, h) // me@x.com, password123
	linkIDP(t, h, session)
	linkIDP(t, h, session) // linked already: no second entry

	attempt, state := startLogin(t, h)
	rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode())
	if rec.Header().Get("Location") != "/" {
		t.Fatalf("provider login = %q", rec.Header().Get("Location"))
	}
	rec = request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"s1","password":"password123"}`, nil, session)
	session = cookieNamed(rec, rest.CookieName)
	if rec.Code != http.StatusOK || session == nil {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body.String())
	}
	// Removing what is no longer there is not something that happened.
	rec = request(h, "POST", "/api/auth/logins/unlink", `{"provider":"idp","subject":"s1","password":"password123"}`, nil, session)
	session = cookieNamed(rec, rest.CookieName)

	got := activity(t, h, session)
	want := []string{"login_unlinked", "logged_in_provider", "login_linked", "signed_up"}
	if a := actions(got); fmt.Sprint(a) != fmt.Sprint(want) {
		t.Fatalf("activity = %v; want %v", a, want)
	}
	for _, i := range []int{0, 1, 2} {
		if got.Activity[i].Detail != "idp" {
			t.Errorf("entry %d = %+v; want the provider's id as detail", i, got.Activity[i])
		}
	}
}

// A provider login that is attached to an account by its verified email is
// the one link nobody confirmed in a session: the owner's log shows it.
func TestActivityRecordsALoginLinkedByEmail(t *testing.T) {
	idp := &fakeIDP{claims: app.OIDCClaims{Subject: "s1", Email: "me@idp.example", EmailVerified: true}}
	h := oidcHandler(t, idp, true)
	logIn := func() *http.Cookie {
		t.Helper()
		attempt, state := startLogin(t, h)
		rec := callback(h, attempt, url.Values{"state": {state}, "code": {"good"}}.Encode())
		c := cookieNamed(rec, rest.CookieName)
		if rec.Header().Get("Location") != "/" || c == nil {
			t.Fatalf("provider login = %q", rec.Header().Get("Location"))
		}
		return c
	}
	logIn() // creates the account, its email verified by the provider
	idp.claims.Subject = "s2"
	session := logIn() // another identity with the same verified email

	got := activity(t, h, session)
	want := []string{"logged_in_provider", "login_linked", "logged_in_provider", "signed_up"}
	if a := actions(got); fmt.Sprint(a) != fmt.Sprint(want) {
		t.Fatalf("activity = %v; want %v", a, want)
	}
	if got.Activity[1].Detail != "idp" || got.Activity[3].Detail != "idp" {
		t.Errorf("details = %+v", got.Activity)
	}
}
