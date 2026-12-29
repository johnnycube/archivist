package rest_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

type connectionsBody struct {
	Connections []struct {
		ID        string `json:"id"`
		Source    string `json:"source"`
		Label     string `json:"label"`
		CreatedAt string `json:"created_at"`
		Events    int    `json:"events"`
	} `json:"connections"`
}

type eventsBody struct {
	Total  int `json:"total"`
	Events []struct {
		ID string `json:"id"`
	} `json:"events"`
}

func TestConnectionsAndTheTimelineFilter(t *testing.T) {
	// One store, so that the connections know their events.
	store := memory.NewStore(memory.Options{})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Accounts, deps.Events, deps.Jobs = store.Users, store.Sessions, store.Accounts, store.Events, store.Jobs
	a := app.New(deps)
	h := rest.New(a, false).Handler()
	c := signup(t, h)

	if rec := request(h, "GET", "/api/connections", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("connections without a session = %d; want 401", rec.Code)
	}
	rec := request(h, "GET", "/api/connections", "", nil, c)
	if got := decodeBody[connectionsBody](t, rec); rec.Code != 200 || got.Connections == nil || len(got.Connections) != 0 {
		t.Fatalf("connections of a new account = %d %s; want an empty list", rec.Code, rec.Body.String())
	}

	// The same export under two labels: two connections with the same events.
	for _, label := range []string{"work", "private"} {
		if rec := upload(t, h, c, "reddit&account="+label, zipBytes(t)); rec.Code != http.StatusAccepted {
			t.Fatalf("upload as %s = %d %s", label, rec.Code, rec.Body.String())
		}
	}
	drain(t, a)
	rec = request(h, "GET", "/api/connections", "", nil, c)
	got := decodeBody[connectionsBody](t, rec)
	if len(got.Connections) != 2 || got.Connections[0].Label != "private" || got.Connections[1].Label != "work" {
		t.Fatalf("connections = %s; want private, then work", rec.Body.String())
	}
	per := got.Connections[0].Events
	for _, conn := range got.Connections {
		if conn.Source != "reddit" || conn.Events != per || per == 0 || conn.CreatedAt == "" || len(conn.ID) != 36 {
			t.Errorf("connection = %+v", conn)
		}
	}

	total := func(query string) int {
		t.Helper()
		rec := request(h, "GET", "/api/events?"+query, "", nil, c)
		if rec.Code != 200 {
			t.Fatalf("GET /api/events?%s = %d %s", query, rec.Code, rec.Body.String())
		}
		return decodeBody[eventsBody](t, rec).Total
	}
	work, private := got.Connections[1].ID, got.Connections[0].ID
	if n := total(""); n != 2*per {
		t.Errorf("all events = %d; want %d", n, 2*per)
	}
	if n := total("connection=" + work); n != per {
		t.Errorf("events of one connection = %d; want %d", n, per)
	}
	if n := total("connection=" + work + "," + private); n != 2*per {
		t.Errorf("events of both = %d; want %d", n, 2*per)
	}
	if n := total("collapse=1&connection=" + work); n != per {
		t.Errorf("collapsed events of one connection = %d; want %d", n, per)
	}
	if n := total("connection=" + strings.ToUpper(work)); n != per { // an id is an id in either case
		t.Errorf("events of the connection in upper case = %d; want %d", n, per)
	}
	if n := total("connection=00000000-0000-4000-8000-000000000000"); n != 0 {
		t.Errorf("events of nobody's connection = %d; want 0", n)
	}
	// The histogram and the export take the filter too.
	for _, path := range []string{"/api/events/histogram?connection=" + work, "/api/export/events?connection=" + work} {
		if rec := request(h, "GET", path, "", nil, c); rec.Code != 200 {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// Something that is not an id is a mistake of the caller, not "no events".
	for _, bad := range []string{"work", "1' OR '1'='1", work + ",x", "00000000000040008000000000000000"} {
		for _, path := range []string{"/api/events", "/api/events/histogram", "/api/export/events"} {
			if rec := request(h, "GET", path+"?connection="+url.QueryEscape(bad), "", nil, c); rec.Code != http.StatusBadRequest {
				t.Errorf("GET %s?connection=%q = %d; want 400", path, bad, rec.Code)
			}
		}
	}

	// Another user sees neither the connections nor, by their ids, the events.
	rec = request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, map[string]string{"RemoteAddr": "198.51.100.7:1"})
	other := cookieNamed(rec, rest.CookieName)
	if other == nil {
		t.Fatalf("second signup = %d %s", rec.Code, rec.Body.String())
	}
	rec = request(h, "GET", "/api/connections", "", nil, other)
	if got := decodeBody[connectionsBody](t, rec); len(got.Connections) != 0 {
		t.Errorf("another user's connections = %s; want none", rec.Body.String())
	}
	rec = request(h, "GET", "/api/events?connection="+work, "", nil, other)
	if got := decodeBody[eventsBody](t, rec); rec.Code != 200 || got.Total != 0 || len(got.Events) != 0 {
		t.Errorf("another user's view of the connection = %d %s; want no events", rec.Code, rec.Body.String())
	}
}
