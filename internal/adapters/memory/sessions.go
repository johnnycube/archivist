package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/johnnycube/archivist/internal/app"
)

// Sessions is an in-memory app.Sessions, keyed by token hash (the application
// layer never hands a store the token itself).
type Sessions struct {
	// IdleTTL ends sessions no Lookup has used for that long (<= 0: never).
	// Set it before the store is used.
	IdleTTL time.Duration

	mu  sync.Mutex
	m   map[string]session // token hash → session
	ttl time.Duration
}

type session struct {
	userID   string
	client   string
	created  time.Time
	authAt   time.Time
	expires  time.Time
	lastSeen time.Time
	// The pending link (see app.Sessions); linkState "" = none.
	linkState   string
	linkExpires time.Time
}

// NewSessions returns an in-memory session store with the given TTL.
func NewSessions(ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = app.DefaultSessionTTL
	}
	return &Sessions{m: map[string]session{}, ttl: ttl}
}

var _ app.Sessions = (*Sessions)(nil)

// live is THE expiry rule: absolute TTL, and the idle TTL if one is set.
func (s *Sessions) live(sess session, now time.Time) bool {
	if !now.Before(sess.expires) {
		return false
	}
	return s.IdleTTL <= 0 || now.Before(sess.lastSeen.Add(s.IdleTTL))
}

func (s *Sessions) Create(ctx context.Context, tokenHash, userID string, now time.Time) error {
	return s.CreateReplacing(ctx, tokenHash, userID, "", now, now)
}

// CreateReplacing creates the session and revokes previousHash if it is the
// same user's, in one step (see app.Sessions).
func (s *Sessions) CreateReplacing(_ context.Context, tokenHash, userID, previousHash string, now, authAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, sess := range s.m { // opportunistic expiry sweep
		if !s.live(sess, now) {
			delete(s.m, h)
		}
	}
	if prev, ok := s.m[previousHash]; ok && prev.userID == userID {
		delete(s.m, previousHash)
	}
	s.m[tokenHash] = session{userID: userID, created: now, authAt: authAt, expires: now.Add(s.ttl), lastSeen: now}
	return nil
}

func (s *Sessions) Lookup(_ context.Context, tokenHash string, now time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[tokenHash]
	if !ok || !s.live(sess, now) {
		return "", false, nil
	}
	if now.Sub(sess.lastSeen) >= app.SessionTouchInterval {
		sess.lastSeen = now
		s.m[tokenHash] = sess
	}
	return sess.userID, true, nil
}

// AuthenticatedAt reports a live session's owner and when its holder proved
// who they are (see app.Sessions).
func (s *Sessions) AuthenticatedAt(_ context.Context, tokenHash string, now time.Time) (string, time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[tokenHash]
	if !ok || !s.live(sess, now) {
		return "", time.Time{}, false, nil
	}
	return sess.userID, sess.authAt, true, nil
}

// SetPendingLink stores the session's pending link (see app.Sessions).
func (s *Sessions) SetPendingLink(_ context.Context, tokenHash, userID, stateHash string, now, expires time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[tokenHash]
	if !ok || sess.userID != userID || !s.live(sess, now) {
		return false, nil
	}
	sess.linkState, sess.linkExpires = stateHash, expires
	s.m[tokenHash] = sess
	return true, nil
}

// TakePendingLink consumes the session's pending link if it is stateHash
// (see app.Sessions).
func (s *Sessions) TakePendingLink(_ context.Context, tokenHash, userID, stateHash string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[tokenHash]
	if !ok || sess.userID != userID || !s.live(sess, now) ||
		stateHash == "" || sess.linkState != stateHash || !now.Before(sess.linkExpires) {
		return false, nil
	}
	sess.linkState, sess.linkExpires = "", time.Time{}
	s.m[tokenHash] = sess
	return true, nil
}

func (s *Sessions) Revoke(_ context.Context, tokenHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, tokenHash)
	return nil
}

func (s *Sessions) RevokeUser(_ context.Context, userID string) error {
	s.deleteUser(userID)
	return nil
}

func (s *Sessions) deleteUser(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, sess := range s.m {
		if sess.userID == userID {
			delete(s.m, h)
		}
	}
}

// List returns the user's live sessions, most recently used first (see
// app.Sessions).
func (s *Sessions) List(_ context.Context, userID string, now time.Time) ([]app.SessionInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []app.SessionInfo
	for h, sess := range s.m {
		if sess.userID == userID && s.live(sess, now) {
			out = append(out, app.SessionInfo{TokenHash: h, Client: sess.client, CreatedAt: sess.created, LastSeenAt: sess.lastSeen})
		}
	}
	slices.SortFunc(out, func(a, b app.SessionInfo) int {
		return cmp.Or(b.LastSeenAt.Compare(a.LastSeenAt), b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.TokenHash, b.TokenHash))
	})
	if len(out) > app.SessionListMax {
		out = out[:app.SessionListMax]
	}
	return out, nil
}

// SetClient labels a session (see app.Sessions).
func (s *Sessions) SetClient(_ context.Context, tokenHash, client string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.m[tokenHash]; ok {
		sess.client = client
		s.m[tokenHash] = sess
	}
	return nil
}

// RevokeOwned revokes the session if it is the user's (see app.Sessions).
func (s *Sessions) RevokeOwned(_ context.Context, userID, tokenHash string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[tokenHash]
	if !ok || sess.userID != userID {
		return false, nil
	}
	delete(s.m, tokenHash)
	return true, nil
}

// RevokeOthers revokes the user's sessions except keepHash (see app.Sessions).
func (s *Sessions) RevokeOthers(_ context.Context, userID, keepHash string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kept, ok := s.m[keepHash]; !ok || kept.userID != userID {
		return 0, nil
	}
	n := 0
	for h, sess := range s.m {
		if sess.userID == userID && h != keepHash {
			delete(s.m, h)
			n++
		}
	}
	return n, nil
}
