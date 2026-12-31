// Package webauthntest is an authenticator for tests: it answers the options
// of a WebAuthn ceremony the way a browser with a passkey does.
package webauthntest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/descope/virtualwebauthn"
)

// Device is one authenticator holding one passkey, used at one origin.
type Device struct {
	// Origin is where the page that asks runs; RPID the relying party id it
	// claims (the origin's host unless a test says otherwise).
	Origin, RPID string
	// Unverified makes the authenticator answer without verifying its user.
	Unverified bool
	// Counter is the signature counter of the next answer.
	Counter uint32

	cred   virtualwebauthn.Credential
	handle []byte
}

// NewDevice returns a device with a fresh key, used at origin.
func NewDevice(origin string) *Device {
	d := &Device{Origin: origin, cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
	if u, err := url.Parse(origin); err == nil {
		d.RPID = u.Hostname()
	}
	return d
}

// CredentialID is the authenticator's id of its passkey.
func (d *Device) CredentialID() []byte { return d.cred.ID }

// Clone returns a second device with the same passkey (a copied credential).
func (d *Device) Clone() *Device {
	c := *d
	return &c
}

func (d *Device) parts() (virtualwebauthn.RelyingParty, virtualwebauthn.Authenticator, virtualwebauthn.Credential) {
	cred := d.cred
	cred.Counter = d.Counter
	auth := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{
		UserHandle: d.handle, UserNotVerified: d.Unverified,
	})
	auth.AddCredential(cred)
	return virtualwebauthn.RelyingParty{Name: "test", ID: d.RPID, Origin: d.Origin}, auth, cred
}

// Create answers creation options (navigator.credentials.create): the
// passkey is made for the user the options name.
func (d *Device) Create(options []byte) ([]byte, error) {
	var o struct {
		PublicKey struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		return nil, err
	}
	handle, err := base64.RawURLEncoding.DecodeString(o.PublicKey.User.ID)
	if err != nil || len(handle) == 0 {
		return nil, fmt.Errorf("creation options without a user id: %s", options)
	}
	d.handle = handle
	parsed, err := virtualwebauthn.ParseAttestationOptions(string(options))
	if err != nil {
		return nil, err
	}
	rp, auth, cred := d.parts()
	return []byte(virtualwebauthn.CreateAttestationResponse(rp, auth, cred, *parsed)), nil
}

// Get answers request options (navigator.credentials.get) with the passkey.
func (d *Device) Get(options []byte) ([]byte, error) {
	parsed, err := virtualwebauthn.ParseAssertionOptions(string(options))
	if err != nil {
		return nil, err
	}
	rp, auth, cred := d.parts()
	d.Counter++
	return []byte(virtualwebauthn.CreateAssertionResponse(rp, auth, cred, *parsed)), nil
}
