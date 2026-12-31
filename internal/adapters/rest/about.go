package rest

import (
	"net/http"
	"time"
)

// BuildInfo says which build of Archivist this is. What is not known is empty.
type BuildInfo struct {
	Version    string
	Commit     string    // the full hash
	CommitDate time.Time // when the commit was made, not when it was built
	Modified   bool      // built from a checkout with uncommitted changes
	GoVersion  string
	Platform   string // "linux/amd64"
}

type aboutDTO struct {
	Version    string     `json:"version"`
	Commit     string     `json:"commit,omitempty"`
	CommitDate *time.Time `json:"commit_date,omitempty"`
	Modified   bool       `json:"modified,omitempty"`
	GoVersion  string     `json:"go_version,omitempty"`
	Platform   string     `json:"platform,omitempty"`
}

func toAboutDTO(b BuildInfo) aboutDTO {
	out := aboutDTO{
		Version: b.Version, Commit: b.Commit, Modified: b.Modified,
		GoVersion: b.GoVersion, Platform: b.Platform,
	}
	if !b.CommitDate.IsZero() {
		out.CommitDate = &b.CommitDate
	}
	return out
}

// handleAbout needs a login: which version runs, and with it which known
// flaws it may have, is not for everybody who can reach the login page.
func (s *Server) handleAbout(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, toAboutDTO(s.Build))
}
