package rest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/johnnycube/archivist/internal/adapters/memory"
	"github.com/johnnycube/archivist/internal/adapters/rest"
	"github.com/johnnycube/archivist/internal/app"
)

// mailbox is the Mailer of these tests.
type mailbox struct {
	mu   sync.Mutex
	sent []app.Mail
}

func (m *mailbox) Send(_ context.Context, mail app.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, mail)
	return nil
}

type resetServer struct {
	t    *testing.T
	h    http.Handler
	mail *mailbox
	n    int
}

func newResetServer(t *testing.T, on bool) *resetServer {
	t.Helper()
	store := memory.NewStore(memory.Options{SessionTTL: time.Hour})
	deps := newDeps(t)
	deps.Users, deps.Sessions, deps.Audit, deps.Attempts = store.Users, store.Sessions, store.Audit, store.Attempts
	deps.Passkeys = store.Passkeys
	s := &resetServer{t: t, mail: &mailbox{}}
	if on {
		deps.Mailer, deps.PublicURL = s.mail, "https://archive.example.com"
		deps.Background = func(task func()) { task() }
	}
	s.h = rest.New(app.New(deps), false).Handler()
	return s
}

// do sends each request from another address: the per-IP limits are not what
// these tests are about.
func (s *resetServer) do(method, url, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	s.n++
	return request(s.h, method, url, body, map[string]string{"RemoteAddr": "198.51.100." + strconv.Itoa(s.n%250+1) + ":1"}, cookies...)
}

var resetToken = regexp.MustCompile(`/reset-password#token=([A-Z2-7]+)`)

func (s *resetServer) lastToken() string {
	s.t.Helper()
	if len(s.mail.sent) == 0 {
		s.t.Fatal("no mail was sent")
	}
	m := resetToken.FindStringSubmatch(s.mail.sent[len(s.mail.sent)-1].Text)
	if m == nil {
		s.t.Fatal("the mail has no link")
	}
	return m[1]
}

func TestPasswordResetOverHTTP(t *testing.T) {
	s := newResetServer(t, true)
	if rec := s.do("GET", "/api/auth/options", ""); !strings.Contains(rec.Body.String(), `"password_reset": true`) {
		t.Fatalf("options = %s", rec.Body.String())
	}
	signup := s.do("POST", "/api/auth/signup", `{"email":"me@example.com","password":"password123"}`)
	session := cookieNamed(signup, rest.CookieName)
	if session == nil {
		t.Fatalf("signup = %d", signup.Code)
	}

	// The answer is the same for an account and for none.
	known := s.do("POST", "/api/auth/password-reset/request", `{"email":"me@example.com"}`)
	unknown := s.do("POST", "/api/auth/password-reset/request", `{"email":"nobody@example.com"}`)
	if known.Code != http.StatusAccepted || unknown.Code != http.StatusAccepted || known.Body.String() != unknown.Body.String() {
		t.Fatalf("known = %d %q, unknown = %d %q", known.Code, known.Body.String(), unknown.Code, unknown.Body.String())
	}
	if len(s.mail.sent) != 1 || s.mail.sent[0].To != "me@example.com" {
		t.Fatalf("mails = %+v", s.mail.sent)
	}
	token := s.lastToken()

	if rec := s.do("POST", "/api/auth/password-reset", `{"token":"`+token+`","password":"short"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a weak password = %d %s", rec.Code, rec.Body.String())
	}
	rec := s.do("POST", "/api/auth/password-reset", `{"token":"`+token+`","password":"a-new-password-1"}`)
	if rec.Code != http.StatusNoContent || cookieNamed(rec, rest.CookieName) != nil {
		t.Fatalf("reset = %d %s (cookie %v); want 204 and no session", rec.Code, rec.Body.String(), cookieNamed(rec, rest.CookieName))
	}
	if rec := s.do("GET", "/api/auth/me", "", session); rec.Code != http.StatusUnauthorized {
		t.Errorf("the session from before the reset = %d; want 401", rec.Code)
	}
	if rec := s.do("POST", "/api/auth/login", `{"email":"me@example.com","password":"password123"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("login with the old password = %d", rec.Code)
	}
	if rec := s.do("POST", "/api/auth/login", `{"email":"me@example.com","password":"a-new-password-1"}`); rec.Code != http.StatusOK {
		t.Errorf("login with the new password = %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{`{"token":"` + token + `","password":"another-password-2"}`, `{"token":"","password":"another-password-2"}`, `{"token":"AAAAAAAAAAAAAAAAAAAAAAAAAA","password":"another-password-2"}`} {
		rec := s.do("POST", "/api/auth/password-reset", body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"reset_expired"`) {
			t.Errorf("%s = %d %s; want 409 reset_expired", body, rec.Code, rec.Body.String())
		}
	}
	if rec := s.do("POST", "/api/auth/password-reset/request", `{"email":"not an address"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("no address = %d", rec.Code)
	}
	if rec := s.do("POST", "/api/auth/password-reset/request", `{"email":`); rec.Code != http.StatusBadRequest {
		t.Errorf("a broken body = %d", rec.Code)
	}
}

// One client asking for many addresses is stopped, with a Retry-After — by
// the route's per-IP bucket or by the use case's count, whichever is first.
func TestPasswordResetRequestsAreThrottledPerClient(t *testing.T) {
	s := newResetServer(t, true)
	from := map[string]string{"RemoteAddr": "203.0.113.9:1"}
	var last *httptest.ResponseRecorder
	for i := range app.MaxPasswordResetRequests + 1 {
		last = request(s.h, "POST", "/api/auth/password-reset/request", `{"email":"n`+strconv.Itoa(i)+`@example.com"}`, from)
		if last.Code == http.StatusTooManyRequests {
			break
		}
		if last.Code != http.StatusAccepted {
			t.Fatalf("request %d = %d", i, last.Code)
		}
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Errorf("after %d requests of one client = %d (Retry-After %q)", app.MaxPasswordResetRequests+1, last.Code, last.Header().Get("Retry-After"))
	}
}

func TestPasswordResetIsNotOfferedWithoutMail(t *testing.T) {
	s := newResetServer(t, false)
	if rec := s.do("GET", "/api/auth/options", ""); !strings.Contains(rec.Body.String(), `"password_reset": false`) {
		t.Errorf("options = %s", rec.Body.String())
	}
	for url, body := range map[string]string{
		"/api/auth/password-reset/request": `{"email":"me@example.com"}`,
		"/api/auth/password-reset":         `{"token":"T","password":"a-new-password-1"}`,
	} {
		if rec := s.do("POST", url, body); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d; want 404", url, rec.Code)
		}
	}
}
