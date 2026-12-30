package rest_test

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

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
			if method == "parameters" { // shared by the path's operations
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
		// Not the API: the web interface, and the description itself.
		if p == "/" || p == "GET /api/openapi.yaml" {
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
	const prefix = "$ref: '#/components/"
	for rest := raw; ; {
		i := strings.Index(rest, prefix)
		if i < 0 {
			break
		}
		rest = rest[i+len(prefix):]
		ref := rest[:strings.Index(rest, "'")]
		kind, name, ok := strings.Cut(ref, "/")
		if _, has := doc.Comp[kind][name]; !ok || !has {
			t.Errorf("$ref to #/components/%s, which does not exist", ref)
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
		// The login's own 401 means "wrong credentials", not "log in first".
		if !strings.HasPrefix(path, "/api/") || name == "POST /api/auth/login" {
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
