package rest_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/johnnycube/archivist/internal/adapters/rest"
)

// Which version runs is told to users only, not to whoever finds the server.
func TestAboutNeedsALogin(t *testing.T) {
	srv := rest.New(newApp(t), false)
	srv.Build = rest.BuildInfo{Version: "1.2.3-test", Commit: "abc", GoVersion: "go9.9"}
	h := srv.Handler()

	rec := request(h, "GET", "/api/about", "", nil)
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "1.2.3-test") {
		t.Fatalf("without a login = %d %s, want a 401 without the version", rec.Code, rec.Body)
	}

	cookie := request(h, "POST", "/api/auth/signup", creds, nil).Result().Cookies()[0]
	rec = request(h, "GET", "/api/about", "", map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version": "1.2.3-test"`) {
		t.Errorf("with a login = %d %s", rec.Code, rec.Body)
	}
}
