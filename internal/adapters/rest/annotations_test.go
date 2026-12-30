package rest_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

type annotatedEvent struct {
	ID        string `json:"id"`
	Favourite bool   `json:"favourite"`
	Note      string `json:"note"`
}

type annotatedPage struct {
	Events []annotatedEvent `json:"events"`
	Items  []struct {
		Kind  string         `json:"kind"`
		Event annotatedEvent `json:"event"`
		ID    string         `json:"id"`
		Note  string         `json:"note"`
	} `json:"items"`
	Total int `json:"total"`
}

func TestAnnotationsOverHTTP(t *testing.T) {
	store := memory.NewStore(memory.Options{})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Accounts, deps.Events, deps.Jobs = store.Users, store.Sessions, store.Accounts, store.Events, store.Jobs
	a := app.New(deps)
	h := rest.New(a, false).Handler()
	c := signup(t, h)
	if rec := upload(t, h, c, "reddit", zipBytes(t)); rec.Code != http.StatusAccepted {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	drain(t, a)
	all := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?limit=50", "", nil, c))
	if len(all.Events) < 3 {
		t.Fatalf("%d events", len(all.Events))
	}
	first, second := all.Events[0].ID, all.Events[1].ID
	url := func(id string) string { return "/api/events/" + id + "/annotation" }

	rec := request(h, "POST", url(first), `{"favourite":true,"note":"  the one about <b>trains</b>\n"}`, nil, c)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"favourite": true`) || !strings.Contains(rec.Body.String(), `"updated_at"`) {
		t.Fatalf("annotate = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "POST", url(second), `{"note":"only a note"}`, nil, c); rec.Code != 200 {
		t.Fatalf("a note alone = %d %s", rec.Code, rec.Body.String())
	}

	// On the event wherever it is read, as written but for the white space.
	const note = "the one about <b>trains</b>"
	one := decodeBody[annotatedEvent](t, request(h, "GET", "/api/events/"+first, "", nil, c))
	if !one.Favourite || one.Note != note {
		t.Errorf("the event = %+v", one)
	}
	page := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?limit=50", "", nil, c))
	if !page.Events[0].Favourite || page.Events[0].Note != note || page.Events[1].Favourite || page.Events[1].Note != "only a note" || page.Events[2].Note != "" {
		t.Errorf("the page = %+v", page.Events[:3])
	}
	if exp := request(h, "GET", "/api/export/events", "", nil, c); !strings.Contains(exp.Body.String(), `"note":"the one about \u003cb\u003etrains\u003c/b\u003e"`) || !strings.Contains(exp.Body.String(), `"favourite":true`) {
		t.Errorf("the export lacks the annotation:\n%.400s", exp.Body.String())
	}

	// The filter, on every read that takes one.
	fav := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?favourite=1", "", nil, c))
	if fav.Total != 1 || len(fav.Events) != 1 || fav.Events[0].ID != first {
		t.Errorf("favourite=1 = %+v", fav)
	}
	col := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?favourite=1&collapse=1", "", nil, c))
	if col.Total != 1 || len(col.Items) != 1 || !strings.Contains(request(h, "GET", "/api/events?favourite=1&collapse=1", "", nil, c).Body.String(), "trains") {
		t.Errorf("collapsed favourites = %+v", col)
	}
	if rec := request(h, "GET", "/api/events/histogram?favourite=1", "", nil, c); rec.Code != 200 {
		t.Errorf("histogram of favourites = %d", rec.Code)
	}
	if none := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?favourite=0", "", nil, c)); none.Total != all.Total {
		t.Errorf("favourite=0 = %d events; want all %d", none.Total, all.Total)
	}
	for _, bad := range []string{"yes", "true", "2", "1,1"} {
		if rec := request(h, "GET", "/api/events?favourite="+bad, "", nil, c); rec.Code != http.StatusBadRequest {
			t.Errorf("favourite=%s = %d; want 400", bad, rec.Code)
		}
	}

	// A part that is not sent stays: the star does not touch the note.
	if rec := request(h, "POST", url(first), `{"favourite":false}`, nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), "trains") {
		t.Errorf("the mark alone = %d %s; want the note kept", rec.Code, rec.Body.String())
	}
	if rec := request(h, "POST", url(first), `{"note":"the one about <b>trains</b>"}`, nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"favourite": false`) {
		t.Errorf("the note alone = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "POST", url(first), `{"favourite":true}`, nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), "trains") {
		t.Errorf("the mark again = %d %s", rec.Code, rec.Body.String())
	}
	for _, empty := range []string{`{}`, `{"favourite":null,"note":null}`} {
		if rec := request(h, "POST", url(first), empty, nil, c); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d; want 400", empty, rec.Code)
		}
	}

	// Refusals.
	for name, tc := range map[string]struct {
		url, body string
		want      int
	}{
		"an unknown event":  {url("00000000-0000-4000-8000-000000000000"), `{"favourite":true}`, 404},
		"what is no id":     {url("nope"), `{"favourite":true}`, 404},
		"a note too long":   {url(first), `{"note":"` + strings.Repeat("x", app.MaxNoteBytes+1) + `"}`, 400},
		"a note with a NUL": {url(first), `{"note":"a\u0000b"}`, 400},
		"a broken body":     {url(first), `{"note":`, 400},
	} {
		if rec := request(h, "POST", tc.url, tc.body, nil, c); rec.Code != tc.want {
			t.Errorf("%s = %d %s; want %d", name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if rec := request(h, "POST", url(first), `{"favourite":true}`, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d; want 401", rec.Code)
	}
	// Somebody else: the event does not exist for them, and nothing changed.
	other := request(h, "POST", "/api/auth/signup", `{"email":"other@x.com","password":"password123"}`, map[string]string{"RemoteAddr": "198.51.100.77:1"})
	oc := cookieNamed(other, rest.CookieName)
	if rec := request(h, "POST", url(first), `{"favourite":false,"note":"mine"}`, nil, oc); rec.Code != http.StatusNotFound {
		t.Errorf("another user's event = %d; want 404", rec.Code)
	}
	if one := decodeBody[annotatedEvent](t, request(h, "GET", "/api/events/"+first, "", nil, c)); one.Note != note {
		t.Errorf("after the refusals the note is %q", one.Note)
	}
	// A note at the limit, counted in bytes.
	if rec := request(h, "POST", url(second), `{"note":"`+strings.Repeat("ä", app.MaxNoteBytes/2)+`"}`, nil, c); rec.Code != 200 {
		t.Errorf("a note of exactly the limit = %d", rec.Code)
	}

	// Nothing marked and no note: gone, and out of the filter.
	rec = request(h, "POST", url(first), `{"favourite":false,"note":" "}`, nil, c)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "updated_at") {
		t.Errorf("clearing = %d %s", rec.Code, rec.Body.String())
	}
	if raw := request(h, "GET", "/api/events/"+first, "", nil, c).Body.String(); strings.Contains(raw, "favourite") || strings.Contains(raw, `"note"`) {
		t.Errorf("a cleared annotation is still on the event: %s", raw)
	}
	if fav := decodeBody[annotatedPage](t, request(h, "GET", "/api/events?favourite=1", "", nil, c)); fav.Total != 0 {
		t.Errorf("favourites after clearing = %d", fav.Total)
	}
}

func TestTagsOverHTTP(t *testing.T) {
	store := memory.NewStore(memory.Options{})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Accounts, deps.Events, deps.Jobs = store.Users, store.Sessions, store.Accounts, store.Events, store.Jobs
	a := app.New(deps)
	h := rest.New(a, false).Handler()
	c := signup(t, h)
	if rec := upload(t, h, c, "reddit", zipBytes(t)); rec.Code != http.StatusAccepted {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	drain(t, a)
	type tagged struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	type page struct {
		Events []tagged `json:"events"`
		Total  int      `json:"total"`
	}
	all := decodeBody[page](t, request(h, "GET", "/api/events?limit=50", "", nil, c))
	if len(all.Events) < 3 {
		t.Fatalf("%d events", len(all.Events))
	}
	first, second := all.Events[0].ID, all.Events[1].ID
	url := func(id string) string { return "/api/events/" + id + "/annotation" }

	if rec := request(h, "GET", "/api/tags", "", nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"tags": []`) {
		t.Errorf("no tags = %d %s", rec.Code, rec.Body.String())
	}
	rec := request(h, "POST", url(first), `{"tags":["  Holiday ","to READ","holiday","<b>x</b>"]}`, nil, c)
	got := decodeBody[tagged](t, rec)
	if rec.Code != 200 || strings.Join(got.Tags, "|") != "<b>x</b>|holiday|to read" {
		t.Fatalf("tagging = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "POST", url(second), `{"tags":["holiday"],"favourite":true}`, nil, c); rec.Code != 200 {
		t.Fatalf("tags with a star = %d %s", rec.Code, rec.Body.String())
	}
	// A star alone leaves the tags; the answer has them.
	if rec := request(h, "POST", url(first), `{"favourite":true}`, nil, c); !strings.Contains(rec.Body.String(), `"to read"`) {
		t.Errorf("a star dropped the tags: %s", rec.Body.String())
	}
	// On the event wherever it is read.
	if one := decodeBody[tagged](t, request(h, "GET", "/api/events/"+first, "", nil, c)); len(one.Tags) != 3 {
		t.Errorf("the event = %+v", one)
	}
	if exp := request(h, "GET", "/api/export/events?tag=to%20read", "", nil, c); strings.Count(exp.Body.String(), `"tags":[`) != 1 || !strings.Contains(exp.Body.String(), `"to read"`) {
		t.Errorf("the export by tag:\n%.400s", exp.Body.String())
	}
	// The list and the filter, which takes a tag in any case.
	tags := request(h, "GET", "/api/tags", "", nil, c).Body.String()
	if strings.Count(tags, `"tag":`) != 3 || !strings.Contains(tags, `"events": 2`) {
		t.Errorf("tags = %s", tags)
	}
	for qs, want := range map[string]int{
		"tag=holiday": 2, "tag=HOLIDAY": 2, "tag=%20Holiday%20": 2, "tag=to%20read": 1, "tag=to%20read,holiday": 2,
		"tag=nothing": 0, "tag=holiday&favourite=1": 2, "tag=to%20read&favourite=1": 1, "tag=": len(all.Events), "tag=,": len(all.Events),
	} {
		if p := decodeBody[page](t, request(h, "GET", "/api/events?limit=50&"+qs, "", nil, c)); p.Total != want {
			t.Errorf("%s: total %d; want %d", qs, p.Total, want)
		}
	}
	if rec := request(h, "GET", "/api/events/histogram?tag=holiday", "", nil, c); rec.Code != 200 {
		t.Errorf("histogram by tag = %d", rec.Code)
	}
	if rec := request(h, "GET", "/api/events?collapse=1&tag=holiday", "", nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total": 2`) {
		t.Errorf("collapsed by tag = %d %s", rec.Code, rec.Body.String())
	}

	// Refusals: nothing is stored of a set with one bad tag.
	long := strings.Repeat("a", app.MaxTagBytes+1)
	many := `"t0"` + strings.Repeat(`,"t`, 0)
	for i := 1; i <= app.MaxTagsPerEvent; i++ {
		many += `,"t` + strings.Repeat("x", i) + `"`
	}
	for name, body := range map[string]string{
		"an empty tag": `{"tags":["fine",""]}`, "a comma": `{"tags":["a,b"]}`, "too long": `{"tags":["` + long + `"]}`,
		"a control character": `{"tags":["a\u0007b"]}`, "too many": `{"tags":[` + many + `]}`, "not a list": `{"tags":"holiday"}`,
		"not strings": `{"tags":[1,2]}`,
	} {
		if rec := request(h, "POST", url(first), body, nil, c); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s; want 400", name, rec.Code, rec.Body.String())
		}
	}
	if one := decodeBody[tagged](t, request(h, "GET", "/api/events/"+first, "", nil, c)); len(one.Tags) != 3 {
		t.Errorf("after the refusals the event = %+v", one)
	}
	// A filter of the most tags at their longest is not too long a parameter.
	full := make([]string, app.MaxFilterTags)
	for i := range full {
		full[i] = fmt.Sprintf("%0*d", app.MaxTagBytes, i)
	}
	if rec := request(h, "GET", "/api/events?tag="+strings.Join(full, ","), "", nil, c); rec.Code != 200 {
		t.Errorf("a filter of %d long tags = %d %.120s", len(full), rec.Code, rec.Body.String())
	}
	for _, qs := range []string{"tag=" + long, "tag=a%07b", "tag=" + strings.Join(full, ",") + ",one-more"} {
		if rec := request(h, "GET", "/api/events?"+qs, "", nil, c); rec.Code != http.StatusBadRequest {
			t.Errorf("%.20s = %d; want 400", qs, rec.Code)
		}
	}
	// [] removes them; null is "unchanged", and alone it is no change.
	if rec := request(h, "POST", url(second), `{"tags":[]}`, nil, c); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"tags": []`) {
		t.Errorf("removing = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(h, "POST", url(first), `{"tags":null}`, nil, c); rec.Code != http.StatusBadRequest {
		t.Errorf("tags null alone = %d; want 400", rec.Code)
	}
	if rec := request(h, "GET", "/api/tags", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("tags without a session = %d", rec.Code)
	}
}
