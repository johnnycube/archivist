package rest_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
	"github.com/johnnycube/archivist/internal/domain"
)

type threadPage struct {
	Events []struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Thread string `json:"thread_external_id"`
	} `json:"events"`
	Total int `json:"total"`
}

func TestConversationFilterOverHTTP(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore(memory.Options{})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Accounts, deps.Events, deps.Jobs = store.Users, store.Sessions, store.Accounts, store.Events, store.Jobs
	h := rest.New(app.New(deps), false).Handler()
	c := signup(t, h)
	me := decodeBody[struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}](t, request(h, "GET", "/api/auth/me", "", nil, c))
	u, ok, err := store.Users.ByEmail(ctx, me.Email)
	if err != nil || !ok {
		t.Fatalf("the signed-up user %q: %v %v", me.Email, ok, err)
	}
	stranger, err := store.Users.Create(ctx, "stranger@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	save := func(user, id, thread string, day int) {
		t.Helper()
		acc, err := store.Accounts.Ensure(ctx, user, "telegram", "")
		if err != nil {
			t.Fatal(err)
		}
		se, _, err := store.Events.Save(ctx, user, acc, domain.Event{
			SourceID: "telegram", ExternalID: id, Type: "telegram.message", Category: domain.CategoryMessage,
			Title: id, ThreadExternalID: thread, OccurredAt: time.Date(2020, 1, day, 0, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = se.ID
	}
	save(u.ID, "a1", "chat-a", 1)
	save(u.ID, "a2", "chat-a", 2)
	save(u.ID, "b1", "chat-b", 3)
	save(u.ID, "lone", "", 4)
	save(stranger.ID, "s1", "chat-a", 5)

	page := decodeBody[threadPage](t, request(h, "GET", "/api/events?thread="+ids["a1"], "", nil, c))
	if page.Total != 2 || len(page.Events) != 2 || page.Events[0].Title != "a2" || page.Events[1].Title != "a1" {
		t.Errorf("thread=a1: %+v", page)
	}
	// With the other filters, upper case, and on the other reads.
	if p := decodeBody[threadPage](t, request(h, "GET", "/api/events?from=2020-01-02&thread="+strings.ToUpper(ids["a1"]), "", nil, c)); p.Total != 1 || p.Events[0].Title != "a2" {
		t.Errorf("thread with from: %+v", p)
	}
	if rec := request(h, "GET", "/api/events?collapse=1&thread="+ids["b1"], "", nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total": 1`) {
		t.Errorf("collapsed = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "GET", "/api/events/histogram?thread="+ids["a1"], "", nil, c); rec.Code != 200 || strings.Count(rec.Body.String(), `"telegram": 1`) != 2 {
		t.Errorf("histogram = %d %s", rec.Code, rec.Body.String())
	}
	exp := request(h, "GET", "/api/export/events?thread="+ids["a1"], "", nil, c)
	if exp.Code != 200 || strings.Count(exp.Body.String(), `"type":"telegram.message"`) != 2 || strings.Contains(exp.Body.String(), `"title":"b1"`) {
		t.Errorf("export = %d\n%s", exp.Code, exp.Body.String())
	}

	// Not an id: the caller's mistake. An event that names no conversation
	// of this user — none, in no thread, or somebody else's — is one answer.
	for _, bad := range []string{"x", "chat-a", ids["a1"] + "0", "%27"} {
		for _, path := range []string{"/api/events", "/api/events/histogram"} {
			if rec := request(h, "GET", path+"?thread="+bad, "", nil, c); rec.Code != http.StatusBadRequest {
				t.Errorf("%s?thread=%s = %d; want 400", path, bad, rec.Code)
			}
		}
	}
	// (The export allows six a minute: one bad request, not four.)
	if rec := request(h, "GET", "/api/export/events?thread=x", "", nil, c); rec.Code != http.StatusBadRequest {
		t.Errorf("export?thread=x = %d; want 400", rec.Code)
	}
	var answers []string
	for _, id := range []string{"00000000-0000-4000-8000-000000000000", ids["lone"], ids["s1"]} {
		for _, path := range []string{"/api/events", "/api/events?collapse=1", "/api/events/histogram", "/api/export/events"} {
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			rec := request(h, "GET", path+sep+"thread="+id, "", nil, c)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s thread=%s = %d %s; want 404", path, id, rec.Code, rec.Body.String())
			}
			answers = append(answers, rec.Body.String())
		}
	}
	for _, a := range answers {
		if a != answers[0] {
			t.Errorf("the refusals differ:\n%s\n%s", answers[0], a)
		}
	}
}
