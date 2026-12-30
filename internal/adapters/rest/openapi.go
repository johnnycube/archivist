package rest

import (
	_ "embed"
	"net/http"
	"strconv"
)

// openAPI is the description of this API (OpenAPI 3.1), served as it is.
// TestOpenAPIMatchesTheRoutes holds it to the routes Handler registers.
//
//go:embed openapi.yaml
var openAPI []byte

// handleOpenAPI serves the description (GET /api/openapi.yaml). It needs no
// login: it says what this software can do, nothing about this installation.
func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(openAPI)))
	_, _ = w.Write(openAPI)
}

// routeMux is a ServeMux that remembers what was registered on it.
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func (m *routeMux) Handle(pattern string, h http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, h)
}

func (m *routeMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(h))
}

// Routes returns the patterns Handler registered ("GET /api/events", ...),
// in order; empty before Handler was called.
func (s *Server) Routes() []string { return append([]string(nil), s.routes...) }
