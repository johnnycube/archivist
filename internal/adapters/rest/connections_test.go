package rest_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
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

func TestRenameConnection(t *testing.T) {
	store := memory.NewStore(memory.Options{})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Accounts, deps.Events, deps.Jobs = store.Users, store.Sessions, store.Accounts, store.Events, store.Jobs
	a := app.New(deps)
	h := rest.New(a, false).Handler()
	c := signup(t, h)
	for _, label := range []string{"work", "private"} {
		if rec := upload(t, h, c, "reddit&account="+label, zipBytes(t)); rec.Code != http.StatusAccepted {
			t.Fatalf("upload as %s = %d %s", label, rec.Code, rec.Body.String())
		}
	}
	list := func() connectionsBody {
		t.Helper()
		return decodeBody[connectionsBody](t, request(h, "GET", "/api/connections", "", nil, c))
	}
	// The imports are still queued: the jobs resolve their label when they run.
	// (The connections exist only once they ran, so there is nothing to rename
	// yet; the busy refusal is the store contract's.)
	drain(t, a)
	before := list()
	private, work := before.Connections[0], before.Connections[1]
	rename := func(id, body string, cookies ...*http.Cookie) (int, string) {
		t.Helper()
		rec := request(h, "POST", "/api/connections/"+id+"/rename", body, nil, cookies...)
		return rec.Code, rec.Body.String()
	}

	if code, _ := rename(work.ID, `{"label":"x"}`); code != http.StatusUnauthorized {
		t.Fatalf("rename without a session = %d; want 401", code)
	}
	for name, c2 := range map[string]struct {
		id, body string
		want     int
		has      string
	}{
		"no label":              {work.ID, `{}`, 400, "label is missing"},
		"an empty label":        {work.ID, `{"label":"  "}`, 400, "1 to 200 bytes"},
		"a long label":          {work.ID, `{"label":"` + strings.Repeat("a", 201) + `"}`, 400, "1 to 200 bytes"},
		"a control character":   {work.ID, `{"label":"a\u0007b"}`, 400, "without control"},
		"a label of the source": {work.ID, `{"label":" private "}`, 409, `"code": "label_taken"`},
		"an unknown id":         {"00000000-0000-4000-8000-000000000000", `{"label":"x"}`, 404, "connection not found"},
		"no id":                 {"nope", `{"label":"x"}`, 404, "connection not found"},
		"not JSON":              {work.ID, `label=x`, 400, ""},
	} {
		if code, body := rename(c2.id, c2.body, c); code != c2.want || !strings.Contains(body, c2.has) {
			t.Errorf("%s: %d %s; want %d with %q", name, code, body, c2.want, c2.has)
		}
	}
	if after := list(); after.Connections[0] != private || after.Connections[1] != work {
		t.Fatalf("connections after refused renames = %+v; want them unchanged", after)
	}

	code, body := rename(work.ID, `{"label":"  Büro 2024 "}`, c)
	if code != 200 || !strings.Contains(body, `"label": "Büro 2024"`) || !strings.Contains(body, `"id": "`+work.ID+`"`) ||
		strings.Contains(body, "user_id") {
		t.Fatalf("rename = %d %s", code, body)
	}
	after := list()
	if after.Connections[0].Label != "Büro 2024" || after.Connections[0].ID != work.ID || after.Connections[0].Events != work.Events {
		t.Errorf("the renamed connection = %+v; want %s with its %d events", after.Connections[0], work.ID, work.Events)
	}
	// The import carries the new label, and reprocessing it adds no connection.
	jobs := decodeBody[struct {
		Imports []struct{ ID, Label string } `json:"jobs"`
	}](t, request(h, "GET", "/api/imports", "", nil, c))
	relabelled := ""
	for _, j := range jobs.Imports {
		if j.Label == "Büro 2024" {
			relabelled = j.ID
		}
		if j.Label == "work" {
			t.Errorf("an import still carries the old label: %+v", j)
		}
	}
	if relabelled == "" {
		t.Fatalf("no import carries the new label: %+v", jobs.Imports)
	}
	if rec := request(h, "POST", "/api/imports/"+relabelled+"/reprocess", "", nil, c); rec.Code != http.StatusAccepted {
		t.Fatalf("reprocess = %d %s", rec.Code, rec.Body.String())
	}
	drain(t, a)
	if again := list(); len(again.Connections) != 2 || again.Connections[0].ID != work.ID {
		t.Errorf("connections after reprocessing the renamed import = %+v; want the same two", again.Connections)
	}

	// Not while an import of the connection waits or runs.
	users, err := store.Users.List(t.Context())
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %d, %v; want the one that signed up", len(users), err)
	}
	waiting, err := store.Jobs.Create(t.Context(), domain.ImportJob{UserID: users[0].ID, Source: "reddit", Label: "private", Status: domain.JobQueued})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := rename(private.ID, `{"label":"later"}`, c); code != http.StatusConflict || !strings.Contains(body, "queued or running") || strings.Contains(body, "code") {
		t.Errorf("rename during an import = %d %s; want 409 without a code", code, body)
	}
	if _, err := store.Jobs.Delete(t.Context(), waiting.UserID, waiting.ID); err != nil {
		t.Fatal(err)
	}

	// Another user cannot rename it, and learns nothing from trying.
	rec := request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, map[string]string{"RemoteAddr": "198.51.100.7:1"})
	other := cookieNamed(rec, rest.CookieName)
	if other == nil {
		t.Fatalf("second signup = %d %s", rec.Code, rec.Body.String())
	}
	if code, body := rename(work.ID, `{"label":"taken over"}`, other); code != 404 || !strings.Contains(body, "connection not found") {
		t.Errorf("rename of another user's connection = %d %s; want 404", code, body)
	}
	if got := list().Connections[0].Label; got != "Büro 2024" {
		t.Errorf("label after another user's attempt = %q", got)
	}
}
