package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Session is one of a user's live sessions as the user may see it.
type Session struct {
	// ID names the session towards its owner. It is derived from the stored
	// token hash but is neither it nor the token: knowing an ID authenticates
	// nothing, it only says which session to end.
	ID         string
	Client     string // what the browser called itself at login; "" = unknown
	CreatedAt  time.Time
	LastSeenAt time.Time // may lag by SessionTouchInterval
	Current    bool      // the session that asked
}

// sessionID is the public name of the session stored under tokenHash.
func sessionID(tokenHash string) string {
	sum := sha256.Sum256([]byte("archivist session id\x00" + tokenHash))
	return hex.EncodeToString(sum[:16])
}

// ListSessions returns userID's live sessions, most recently used first.
// currentToken marks the one that asks.
func (a AuthService) ListSessions(ctx context.Context, userID, currentToken string) ([]Session, error) {
	infos, err := a.Sessions.List(ctx, userID, clockOrNow(a.Clock))
	if err != nil {
		return nil, err
	}
	current := ""
	if currentToken != "" {
		current = hashSessionToken(currentToken)
	}
	out := make([]Session, 0, len(infos))
	for _, i := range infos {
		out = append(out, Session{
			ID: sessionID(i.TokenHash), Client: i.Client,
			CreatedAt: i.CreatedAt, LastSeenAt: i.LastSeenAt,
			Current: i.TokenHash == current,
		})
	}
	return out, nil
}

// RevokeSession ends the session of userID that id names: ErrNotFound when
// there is none (never somebody else's — the id is looked up among the user's
// own sessions only, the SessionListMax most recently used). Ending the
// session that asks (currentToken) is a logout, reported as current.
func (a AuthService) RevokeSession(ctx context.Context, userID, id, currentToken string) (current bool, err error) {
	infos, err := a.Sessions.List(ctx, userID, clockOrNow(a.Clock))
	if err != nil {
		return false, err
	}
	for _, i := range infos {
		if sessionID(i.TokenHash) != id {
			continue
		}
		// Gone in the meantime (expired, revoked elsewhere) is what was asked for.
		revoked, err := a.Sessions.RevokeOwned(ctx, userID, i.TokenHash)
		if err != nil {
			return false, err
		}
		if revoked {
			a.audit(ctx, userID, AuditSessionRevoked, "")
		}
		return currentToken != "" && i.TokenHash == hashSessionToken(currentToken), nil
	}
	return false, ErrNotFound
}

// RevokeOtherSessions ends every session of userID except the one that asks
// and reports how many. If the asking session is no longer the user's (it
// was ended before this ran), nothing is revoked. Two sessions asking at the
// very same moment may still end each other; the account is then signed out
// everywhere, which is the safe direction.
func (a AuthService) RevokeOtherSessions(ctx context.Context, userID, currentToken string) (int, error) {
	if currentToken == "" {
		return 0, ErrInvalidCredentials
	}
	n, err := a.Sessions.RevokeOthers(ctx, userID, hashSessionToken(currentToken))
	if err == nil && n > 0 {
		a.audit(ctx, userID, AuditOtherSessionsRevoked, "")
	}
	return n, err
}

// LabelSession records what the client of the session just issued calls
// itself (a browser's User-Agent). The label is the client's own text: it is
// cleaned and cut here, shown to the session's owner and used for nothing
// else.
func (a AuthService) LabelSession(ctx context.Context, token, client string) error {
	if token == "" {
		return nil
	}
	client = cleanClientLabel(client)
	if client == "" {
		return nil
	}
	return a.Sessions.SetClient(ctx, hashSessionToken(token), client)
}

// cleanClientLabel keeps the printable characters of valid UTF-8 text, at
// most SessionClientMax bytes of them, cut at a character boundary.
func cleanClientLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > SessionClientMax {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
