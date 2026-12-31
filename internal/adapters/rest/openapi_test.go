package rest_test

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

// openAPIDoc is as much of an OpenAPI document as the tests look at.
type openAPIDoc struct {
	OpenAPI string                               `yaml:"openapi"`
	Paths   map[string]map[string]yaml.Node      `yaml:"paths"`
	Comp    map[string]map[string]map[string]any `yaml:"components"`
}

type openAPIOp struct {
	Tags      []string         `yaml:"tags"`
	ID        string           `yaml:"operationId"`
	Summary   string           `yaml:"summary"`
	Security  []map[string]any `yaml:"security"`
	Responses map[string]any   `yaml:"responses"`
}

func loadOpenAPI(t *testing.T) (openAPIDoc, string) {
	t.Helper()
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.yaml is not YAML: %v", err)
	}
	return doc, string(raw)
}

// operations lists a document's operations as mux patterns.
func (d openAPIDoc) operations() map[string]openAPIOp {
	out := map[string]openAPIOp{}
	for path, item := range d.Paths {
		for method, node := range item {
			// What is not an operation: parameters shared by the path's
			// operations, and its own summary or description.
			if !slices.Contains([]string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}, method) {
				continue
			}
			var op openAPIOp
			if err := node.Decode(&op); err != nil {
				panic(method + " " + path + ": " + err.Error())
			}
			out[strings.ToUpper(method)+" "+path] = op
		}
	}
	return out
}

// The description and the server say the same: every route that is
// registered is described, and nothing is described that is not served.
func TestOpenAPIMatchesTheRoutes(t *testing.T) {
	doc, _ := loadOpenAPI(t)
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Errorf("openapi: %q", doc.OpenAPI)
	}
	srv := rest.New(app.New(newDeps(t)), false)
	srv.Handler()
	served := map[string]bool{}
	for _, p := range srv.Routes() {
		// Not the API: the web interface, the 404 for the rest of /api/, and
		// the description itself.
		if p == "/" || p == "/api/" || p == "GET /api/openapi.yaml" {
			continue
		}
		served[p] = true
	}
	if len(served) < 40 {
		t.Fatalf("only %d routes registered: %v", len(served), srv.Routes())
	}
	described := doc.operations()
	var missing, extra []string
	for p := range served {
		if _, ok := described[p]; !ok {
			missing = append(missing, p)
		}
	}
	for p := range described {
		if !served[p] {
			extra = append(extra, p)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("served but not in openapi.yaml:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(extra) > 0 {
		t.Errorf("in openapi.yaml but not served:\n  %s", strings.Join(extra, "\n  "))
	}
}

// Every operation is complete enough to be read, and every $ref points at
// something that is there.
func TestOpenAPIIsWellFormed(t *testing.T) {
	doc, raw := loadOpenAPI(t)
	ids := map[string]string{}
	for name, op := range doc.operations() {
		if op.Summary == "" || len(op.Tags) != 1 || len(op.Responses) == 0 {
			t.Errorf("%s: summary %q, tags %v, %d responses", name, op.Summary, op.Tags, len(op.Responses))
		}
		if other, dup := ids[op.ID]; op.ID == "" || dup {
			t.Errorf("%s: operationId %q (also %q)", name, op.ID, other)
		}
		ids[op.ID] = name
	}
	// A {name} in a path is a parameter the document declares somewhere.
	for path := range doc.Paths {
		for _, m := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(path, -1) {
			if !strings.Contains(raw, "name: "+m[1]+"\n") {
				t.Errorf("%s: no parameter named %q is declared", path, m[1])
			}
		}
	}
	// Every $ref, however it is quoted.
	refs := regexp.MustCompile(`\$ref['"]?:\s*['"]?([^'"\s}]+)`).FindAllStringSubmatch(raw, -1)
	if len(refs) < 100 {
		t.Fatalf("only %d $refs found", len(refs))
	}
	for _, m := range refs {
		ref, local := strings.CutPrefix(m[1], "#/components/")
		kind, name, ok := strings.Cut(ref, "/")
		if _, has := doc.Comp[kind][name]; !local || !ok || !has {
			t.Errorf("$ref %s points at nothing in this document", m[1])
		}
	}
}

// What needs a login says so, and the other way round: probed against the
// server, not read from the code.
func TestOpenAPISecurityMatchesTheServer(t *testing.T) {
	doc, _ := loadOpenAPI(t)
	h := rest.New(app.New(newDeps(t)), false).Handler()
	n := 0
	for name, op := range doc.operations() {
		method, path, _ := strings.Cut(name, " ")
		// The logins' own 401 means "wrong credentials", not "log in first".
		if !strings.HasPrefix(path, "/api/") || name == "POST /api/auth/login" || name == "POST /api/auth/passkey/login" {
			continue
		}
		// An id that is one, so that a route's own validation is not the answer.
		path = strings.NewReplacer("{id}", "00000000-0000-4000-8000-000000000000", "{idx}", "0").Replace(path)
		// Each from an address of its own: the per-client limits are not the question.
		n++
		rec := request(h, method, path, "{}", map[string]string{"RemoteAddr": fmt.Sprintf("10.9.%d.%d:4000", n/250, n%250+1)})
		needsLogin := rec.Code == http.StatusUnauthorized
		says := false
		for _, s := range op.Security {
			if _, ok := s["session"]; ok {
				says = true
			}
		}
		if needsLogin != says {
			t.Errorf("%s: without a session the server answers %d, the description says session=%v", name, rec.Code, says)
		}
	}
}

func TestOpenAPIIsServed(t *testing.T) {
	h := rest.New(app.New(newDeps(t)), false).Handler()
	rec := request(h, "GET", "/api/openapi.yaml", "", nil)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "openapi: 3.1") || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/yaml") {
		t.Errorf("GET /api/openapi.yaml = %d %q %.40q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// A path under /api/ that is not an endpoint is a JSON 404 — not the web
// interface's page with a 200, which a script would take for success.
func TestUnknownAPIPathsAreJSON404(t *testing.T) {
	h := rest.New(app.New(newDeps(t)), false).Handler()
	for _, c := range [][2]string{{"GET", "/api/nope"}, {"GET", "/api/"}, {"POST", "/api/auth/me"}, {"DELETE", "/api/events"}, {"PUT", "/api/openapi.yaml"}} {
		rec := request(h, c[0], c[1], "", nil)
		if rec.Code != http.StatusNotFound || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("%s %s = %d %q %.60q; want a JSON 404", c[0], c[1], rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
	// The web interface still answers its own paths, also unknown ones.
	if rec := request(h, "GET", "/account", "", nil); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("GET /account = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// Lists and maps the description calls required are never null on the wire:
// an import that left no file unread reports [], not null.
func TestRequiredListsAreNotNull(t *testing.T) {
	a := app.New(newDeps(t))
	h := rest.New(a, false).Handler()
	c := signup(t, h)
	rec := upload(t, h, c, "reddit", zipBytes(t))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	drain(t, a)
	for _, path := range []string{"/api/imports", "/api/events", "/api/events?collapse=1", "/api/events?q=nothing-has-this", "/api/connections", "/api/tags", "/api/sources", "/api/events/histogram", "/api/auth/sessions", "/api/auth/activity", "/api/auth/logins", "/api/auth/passkeys", "/api/auth/me", "/api/auth/options"} {
		body := request(h, "GET", path, "", nil, c).Body.String()
		if strings.Contains(body, ": null") {
			t.Errorf("GET %s has a null:\n%s", path, body)
		}
	}
	if job := request(h, "GET", "/api/imports", "", nil, c).Body.String(); !strings.Contains(job, `"generic_members": [`) || !strings.Contains(job, `"per_type": {`) {
		t.Errorf("the import's report:\n%s", job)
	}
}
