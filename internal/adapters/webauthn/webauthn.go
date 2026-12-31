// Package webauthn implements app.PasskeyVerifier on go-webauthn: the options
// a browser passes to navigator.credentials and the verification of what
// comes back.
package webauthn

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"

	"github.com/johnnycube/archivist/internal/app"
)

// Verifier is an app.PasskeyVerifier for one relying party: the server at
// one public address.
type Verifier struct{ w *wa.WebAuthn }

var _ app.PasskeyVerifier = (*Verifier)(nil)

// ErrInsecureOrigin is New's refusal of an address browsers offer no
// WebAuthn on: anything but https, except http on localhost.
var ErrInsecureOrigin = errors.New("passkeys need https (or http://localhost)")

// New returns the verifier for the server reached at publicURL
// (scheme://host[:port]). The host is the relying party id passkeys are
// bound to — a passkey made for it works at no other address — and the URL
// the one origin responses are accepted from. displayName is what
// authenticators show beside the account.
func New(publicURL, displayName string) (*Verifier, error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("public URL %q: want scheme://host[:port]", publicURL)
	}
	host := strings.ToLower(u.Hostname()) // browsers compare the lower-case form
	if u.Scheme == "http" && host != "localhost" {
		return nil, fmt.Errorf("%w: %s", ErrInsecureOrigin, publicURL)
	}
	if net.ParseIP(host) != nil {
		return nil, fmt.Errorf("public URL %q: passkeys need a host name, not an IP address", publicURL)
	}
	required := true
	w, err := wa.New(&wa.Config{
		RPID:          host,
		RPDisplayName: displayName,
		RPOrigins:     []string{u.Scheme + "://" + strings.ToLower(u.Host)},
		// No attestation: who made the authenticator is nothing this server
		// decides on, and not asking spares the user a consent prompt.
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: &required,
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: wa.TimeoutsConfig{
			Login:        wa.TimeoutConfig{Enforce: true, Timeout: app.PasskeyCeremonyWindow, TimeoutUVD: app.PasskeyCeremonyWindow},
			Registration: wa.TimeoutConfig{Enforce: true, Timeout: app.PasskeyCeremonyWindow, TimeoutUVD: app.PasskeyCeremonyWindow},
		},
	})
	if err != nil {
		return nil, err
	}
	return &Verifier{w: w}, nil
}

// user is a wa.User: the handle is the user id, the credentials the records
// of the passkeys given.
type user struct {
	id, name string
	creds    []wa.Credential
}

func (u user) WebAuthnID() []byte                   { return []byte(u.id) }
func (u user) WebAuthnName() string                 { return u.name }
func (u user) WebAuthnDisplayName() string          { return u.name }
func (u user) WebAuthnCredentials() []wa.Credential { return u.creds }

// rejected wraps a verification failure for the log. The reason quotes what
// the client sent (the origin it claims, for one), so it is cut short: a
// log line is not the client's to fill.
func rejected(err error) error {
	reason := err.Error()
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.DevInfo != "" {
		reason = pe.Details + " (" + pe.DevInfo + ")"
	}
	if len(reason) > maxReasonBytes {
		reason = strings.ToValidUTF8(reason[:maxReasonBytes], "") + "…"
	}
	return fmt.Errorf("%w: %s", app.ErrPasskeyRejected, reason)
}

const maxReasonBytes = 300

// credentials decodes the records of passkeys; one that does not decode is
// an error — it is this package that wrote it.
func credentials(passkeys []app.Passkey) ([]wa.Credential, error) {
	out := make([]wa.Credential, 0, len(passkeys))
	for _, p := range passkeys {
		var c wa.Credential
		if err := json.Unmarshal(p.Record, &c); err != nil {
			return nil, fmt.Errorf("passkey %s: stored record: %w", p.ID, err)
		}
		out = append(out, c)
	}
	return out, nil
}

func (v *Verifier) userOf(u app.PasskeyUser, existing []app.Passkey) (user, error) {
	creds, err := credentials(existing)
	return user{id: u.ID, name: u.Name, creds: creds}, err
}

func session(state []byte) (wa.SessionData, error) {
	var s wa.SessionData
	if err := json.Unmarshal(state, &s); err != nil {
		return s, fmt.Errorf("ceremony state: %w", err)
	}
	return s, nil
}

// BeginRegistration issues creation options for u, excluding the
// authenticators that hold one of existing.
func (v *Verifier) BeginRegistration(u app.PasskeyUser, existing []app.Passkey) (options, state []byte, err error) {
	usr, err := v.userOf(u, existing)
	if err != nil {
		return nil, nil, err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(usr.creds))
	for _, c := range usr.creds {
		exclude = append(exclude, c.Descriptor())
	}
	creation, sess, err := v.w.BeginRegistration(usr, wa.WithExclusions(exclude))
	if err != nil {
		return nil, nil, err
	}
	return marshalBoth(creation, sess)
}

// FinishRegistration verifies the response to BeginRegistration.
func (v *Verifier) FinishRegistration(u app.PasskeyUser, existing []app.Passkey, state, response []byte) (credentialID, record []byte, err error) {
	usr, err := v.userOf(u, existing)
	if err != nil {
		return nil, nil, err
	}
	sess, err := session(state)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return nil, nil, rejected(err)
	}
	cred, err := v.w.CreateCredential(usr, sess, parsed)
	if err != nil {
		return nil, nil, rejected(err)
	}
	if !cred.Flags.UserVerified { // the library checks it; this is the property the login rests on
		return nil, nil, rejected(errors.New("the authenticator did not verify its user"))
	}
	record, err = json.Marshal(cred)
	return cred.ID, record, err
}

// BeginLogin issues request options that name no account.
func (v *Verifier) BeginLogin() (options, state []byte, err error) {
	assertion, sess, err := v.w.BeginDiscoverableLogin(wa.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, nil, err
	}
	return marshalBoth(assertion, sess)
}

// FinishLogin verifies the response to BeginLogin against the passkey find
// returns for its credential id.
func (v *Verifier) FinishLogin(state, response []byte, find func(credentialID []byte) (app.Passkey, error)) (app.PasskeyAssertion, error) {
	sess, err := session(state)
	if err != nil {
		return app.PasskeyAssertion{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return app.PasskeyAssertion{}, rejected(err)
	}
	var (
		passkey app.Passkey
		findErr error
	)
	_, cred, err := v.w.ValidatePasskeyLogin(func(rawID, userHandle []byte) (wa.User, error) {
		if passkey, findErr = find(rawID); findErr != nil {
			return nil, findErr
		}
		if string(userHandle) != passkey.UserID {
			return nil, errors.New("the user handle is not the passkey's user")
		}
		creds, err := credentials([]app.Passkey{passkey})
		if err != nil {
			findErr = err
			return nil, err
		}
		return user{id: passkey.UserID, creds: creds}, nil
	}, sess, parsed)
	if findErr != nil {
		return app.PasskeyAssertion{}, findErr
	}
	if err != nil {
		return app.PasskeyAssertion{}, rejected(err)
	}
	// The library refuses an assertion without user verification (the session
	// asks for it); this reads the assertion's own flag, not the stored one.
	if !parsed.Response.AuthenticatorData.Flags.UserVerified() {
		return app.PasskeyAssertion{}, rejected(errors.New("the authenticator did not verify its user"))
	}
	record, err := json.Marshal(cred)
	if err != nil {
		return app.PasskeyAssertion{}, err
	}
	return app.PasskeyAssertion{Passkey: passkey, Record: record, Cloned: cred.Authenticator.CloneWarning}, nil
}

func marshalBoth(options any, sess *wa.SessionData) ([]byte, []byte, error) {
	o, err := json.Marshal(options)
	if err != nil {
		return nil, nil, err
	}
	s, err := json.Marshal(sess)
	return o, s, err
}
