package app

import (
	"context"
	"time"
)

// What the audit log records (AuditEntry.Action). The values are stored and
// go over the wire: never rename one, add new ones.
const (
	AuditSignedUp              = "signed_up"               // detail: provider id, when a provider login created it
	AuditLoggedIn              = "logged_in"               // with the password
	AuditLoggedInProvider      = "logged_in_provider"      // detail: provider id
	AuditPasswordChanged       = "password_changed"        // by the owner
	AuditPasswordReset         = "password_reset"          // by the operator
	AuditPasswordResetByMail   = "password_reset_email"    // by the owner, through a link sent by email
	AuditLoginLinked           = "login_linked"            // detail: provider id
	AuditLoginUnlinked         = "login_unlinked"          // detail: provider id
	AuditLoginsUnlinkedByAdm   = "logins_unlinked"         // by the operator
	AuditSessionRevoked        = "session_revoked"         // one, by the owner
	AuditOtherSessionsRevoked  = "other_sessions_revoked"  // all others, by the owner
	AuditTwoFactorEnabled      = "two_factor_enabled"      // by the owner
	AuditTwoFactorDisabled     = "two_factor_disabled"     // by the owner
	AuditTwoFactorReset        = "two_factor_reset"        // switched off by the operator
	AuditRecoveryCodeUsed      = "recovery_code_used"      // a login with a recovery code
	AuditRecoveryCodesReplaced = "recovery_codes_replaced" // by the owner
	AuditLoggedInPasskey       = "logged_in_passkey"       // detail: the passkey's name
	AuditPasskeyAdded          = "passkey_added"           // detail: its name
	AuditPasskeyRemoved        = "passkey_removed"         // detail: its name
	AuditPasskeysRemovedByAdm  = "passkeys_removed"        // all, by the operator
	AuditPasskeyCloned         = "passkey_cloned"          // a login refused: the counter went backwards; detail: its name
)

// auditTimeout bounds writing one audit entry.
const auditTimeout = 5 * time.Second

// Client is where a request came from, as the HTTP edge saw it. It travels in
// the context because it is about the request, not about any one use case.
type Client struct {
	IP    string
	Agent string
}

type clientKey struct{}

// WithClient returns ctx carrying c for the audit log.
func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

func clientFrom(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}

// audit records that action happened to userID. It never fails the action it
// describes: an entry that cannot be written is logged and given up — the
// change itself has happened and must be reported as such.
func (a AuthService) audit(ctx context.Context, userID, action, detail string) {
	if a.Audit == nil || userID == "" {
		return
	}
	c := clientFrom(ctx)
	e := AuditEntry{
		UserID: userID, At: clockOrNow(a.Clock), Action: action, Detail: detail,
		IP: cleanClientLabel(c.IP), Client: cleanClientLabel(c.Agent),
	}
	// The request may be over (a redirect already sent) while this still
	// belongs to what it did — but a store that does not answer must not
	// hold the response for longer than auditTimeout.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	if err := a.Audit.Record(rctx, e); err != nil {
		a.log().Warn("audit entry not recorded", "action", action, "user", userID, "err", err)
	}
}

// Activity returns the newest entries of userID's audit log, newest first.
func (a AuthService) Activity(ctx context.Context, userID string) ([]AuditEntry, error) {
	if a.Audit == nil {
		return nil, nil
	}
	return a.Audit.List(ctx, userID, AuditListMax)
}
