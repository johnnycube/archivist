package webauthn_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/descope/virtualwebauthn"

	"github.com/johnnycube/archivist/internal/adapters/webauthn"
	"github.com/johnnycube/archivist/internal/app"
)

const (
	origin = "https://archive.example.com"
	userID = "11111111-1111-4111-8111-111111111111"
)

var (
	rp      = virtualwebauthn.RelyingParty{Name: "Archivist", ID: "archive.example.com", Origin: origin}
	account = app.PasskeyUser{ID: userID, Name: "me@example.com"}
)

func verifier(t *testing.T) *webauthn.Verifier {
	t.Helper()
	v, err := webauthn.New(origin, "Archivist")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// device is an authenticator that verifies its user and one credential on it.
type device struct {
	auth virtualwebauthn.Authenticator
	cred virtualwebauthn.Credential
}

func newDevice(o virtualwebauthn.AuthenticatorOptions) *device {
	o.UserHandle = []byte(userID)
	d := &device{auth: virtualwebauthn.NewAuthenticatorWithOptions(o), cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)}
	d.auth.AddCredential(d.cred)
	return d
}

// register runs a registration of d at party and returns the stored passkey.
func register(t *testing.T, v *webauthn.Verifier, d *device, party virtualwebauthn.RelyingParty) (app.Passkey, error) {
	t.Helper()
	options, state, err := v.BeginRegistration(account, nil)
	if err != nil {
		t.Fatalf("BeginRegistration: %v", err)
	}
	parsed, err := virtualwebauthn.ParseAttestationOptions(string(options))
	if err != nil {
		t.Fatalf("the options are not creation options: %v\n%s", err, options)
	}
	response := virtualwebauthn.CreateAttestationResponse(party, d.auth, d.cred, *parsed)
	id, record, err := v.FinishRegistration(account, nil, state, []byte(response))
	return app.Passkey{ID: "pk-1", UserID: userID, CredentialID: id, Record: record}, err
}

func finder(passkeys ...app.Passkey) func([]byte) (app.Passkey, error) {
	return func(id []byte) (app.Passkey, error) {
		for _, p := range passkeys {
			if string(p.CredentialID) == string(id) {
				return p, nil
			}
		}
		return app.Passkey{}, app.ErrNotFound
	}
}

// login runs a login with d at party.
func login(t *testing.T, v *webauthn.Verifier, d *device, party virtualwebauthn.RelyingParty, find func([]byte) (app.Passkey, error)) (app.PasskeyAssertion, error) {
	t.Helper()
	options, state, err := v.BeginLogin()
	if err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	parsed, err := virtualwebauthn.ParseAssertionOptions(string(options))
	if err != nil {
		t.Fatalf("the options are not request options: %v\n%s", err, options)
	}
	return v.FinishLogin(state, []byte(virtualwebauthn.CreateAssertionResponse(party, d.auth, d.cred, *parsed)), find)
}

func TestRegistrationAndLogin(t *testing.T) {
	v := verifier(t)
	d := newDevice(virtualwebauthn.AuthenticatorOptions{})
	p, err := register(t, v, d, rp)
	if err != nil {
		t.Fatalf("registration: %v", err)
	}
	if string(p.CredentialID) != string(d.cred.ID) || !json.Valid(p.Record) {
		t.Fatalf("registered passkey = %+v", p)
	}
	got, err := login(t, v, d, rp, finder(p))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if got.Passkey.ID != "pk-1" || got.Cloned || !json.Valid(got.Record) {
		t.Errorf("assertion = %+v", got)
	}
	// A second login with the record of the first: the counter moved on.
	p.Record = got.Record
	d.auth.AddCredential(d.cred)
	if got, err := login(t, v, d, rp, finder(p)); err != nil || got.Cloned {
		t.Errorf("second login = %+v, %v", got, err)
	}
}

func TestTheOptionsAskForAVerifiedDiscoverableCredential(t *testing.T) {
	v := verifier(t)
	options, state, err := v.BeginRegistration(account, nil)
	if err != nil {
		t.Fatal(err)
	}
	var creation struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RP        struct{ ID, Name string }
			User      struct{ ID, Name string }
			Selection struct {
				ResidentKey      string `json:"residentKey"`
				UserVerification string `json:"userVerification"`
			} `json:"authenticatorSelection"`
			Attestation string `json:"attestation"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &creation); err != nil {
		t.Fatal(err)
	}
	pk := creation.PublicKey
	if pk.RP.ID != "archive.example.com" || pk.User.Name != "me@example.com" || pk.Selection.ResidentKey != "required" ||
		pk.Selection.UserVerification != "required" || len(pk.Challenge) < 32 || (pk.Attestation != "none" && pk.Attestation != "") {
		t.Errorf("creation options = %s", options)
	}
	if !strings.Contains(string(state), pk.Challenge) {
		t.Error("the state does not hold the challenge of the options")
	}
	options2, _, _ := v.BeginRegistration(account, nil)
	if string(options) == string(options2) {
		t.Error("two ceremonies got the same challenge")
	}
	login, _, err := v.BeginLogin()
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		PublicKey struct {
			RPID             string `json:"rpId"`
			UserVerification string `json:"userVerification"`
			Allow            []any  `json:"allowCredentials"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(login, &request); err != nil {
		t.Fatal(err)
	}
	if request.PublicKey.RPID != "archive.example.com" || request.PublicKey.UserVerification != "required" || len(request.PublicKey.Allow) != 0 {
		t.Errorf("request options = %s", login)
	}
}

func TestWhatDoesNotVerifyIsRejected(t *testing.T) {
	v := verifier(t)
	good := newDevice(virtualwebauthn.AuthenticatorOptions{})
	p, err := register(t, v, good, rp)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := virtualwebauthn.RelyingParty{Name: "Evil", ID: "archive.example.com", Origin: "https://evil.example"}
	otherRP := virtualwebauthn.RelyingParty{Name: "Evil", ID: "evil.example", Origin: origin}
	unverified := newDevice(virtualwebauthn.AuthenticatorOptions{UserNotVerified: true})

	rejected := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, app.ErrPasskeyRejected) {
			t.Errorf("%s: err = %v; want ErrPasskeyRejected", what, err)
		}
	}
	_, err = register(t, v, newDevice(virtualwebauthn.AuthenticatorOptions{}), elsewhere)
	rejected("a registration from another origin", err)
	_, err = register(t, v, newDevice(virtualwebauthn.AuthenticatorOptions{}), otherRP)
	rejected("a registration for another relying party", err)
	_, err = register(t, v, unverified, rp)
	rejected("a registration without user verification", err)

	_, err = login(t, v, good, elsewhere, finder(p))
	rejected("a login from another origin", err)
	_, err = login(t, v, good, otherRP, finder(p))
	rejected("a login for another relying party", err)

	// The same credential id, but not the key that was registered.
	forged := newDevice(virtualwebauthn.AuthenticatorOptions{})
	forged.cred.ID = good.cred.ID
	_, err = login(t, v, forged, rp, finder(p))
	rejected("a login signed with another key", err)

	// The right key on an authenticator that did not verify its user.
	lax := newDevice(virtualwebauthn.AuthenticatorOptions{UserNotVerified: true})
	lax.cred = good.cred
	_, err = login(t, v, lax, rp, finder(p))
	rejected("a login without user verification", err)

	// The passkey belongs to somebody else than the handle says.
	foreign := p
	foreign.UserID = "22222222-2222-4222-8222-222222222222"
	_, err = login(t, v, good, rp, finder(foreign))
	rejected("a login whose user handle is not the passkey's user", err)

	// An answer to one challenge does not answer another.
	options, _, _ := v.BeginLogin()
	_, otherState, _ := v.BeginLogin()
	parsed, _ := virtualwebauthn.ParseAssertionOptions(string(options))
	_, err = v.FinishLogin(otherState, []byte(virtualwebauthn.CreateAssertionResponse(rp, good.auth, good.cred, *parsed)), finder(p))
	rejected("an answer to another challenge", err)

	// What goes to the log is bounded, whatever the client claims.
	long := newDevice(virtualwebauthn.AuthenticatorOptions{})
	_, err = register(t, v, long, virtualwebauthn.RelyingParty{ID: rp.ID, Origin: "https://" + strings.Repeat("a", 20000) + ".example"})
	rejected("a registration from a very long origin", err)
	if err != nil && len(err.Error()) > 400 {
		t.Errorf("the rejection's text is %d bytes long", len(err.Error()))
	}

	for _, garbage := range []string{"", "{}", "null", `{"id":"x"}`, strings.Repeat("[", 5000)} {
		_, _, state, _ := beginBoth(t, v)
		_, err := v.FinishLogin(state, []byte(garbage), finder(p))
		rejected("a login response that is not one", err)
		_, _, err = v.FinishRegistration(account, nil, state, []byte(garbage))
		rejected("a registration response that is not one", err)
	}
}

func beginBoth(t *testing.T, v *webauthn.Verifier) (regOptions, regState, loginState, loginOptions []byte) {
	t.Helper()
	regOptions, regState, err := v.BeginRegistration(account, nil)
	if err != nil {
		t.Fatal(err)
	}
	loginOptions, loginState, err = v.BeginLogin()
	if err != nil {
		t.Fatal(err)
	}
	return regOptions, regState, loginState, loginOptions
}

func TestAnUnknownPasskeyIsTheFindersError(t *testing.T) {
	v := verifier(t)
	d := newDevice(virtualwebauthn.AuthenticatorOptions{})
	if _, err := login(t, v, d, rp, finder()); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("login with an unknown passkey: %v; want ErrNotFound", err)
	}
	boom := errors.New("database down")
	if _, err := login(t, v, d, rp, func([]byte) (app.Passkey, error) { return app.Passkey{}, boom }); !errors.Is(err, boom) || errors.Is(err, app.ErrPasskeyRejected) {
		t.Errorf("login while the store fails: %v; want the store's error", err)
	}
}

func TestACounterThatWentBackwardsIsReported(t *testing.T) {
	v := verifier(t)
	d := newDevice(virtualwebauthn.AuthenticatorOptions{})
	p, err := register(t, v, d, rp)
	if err != nil {
		t.Fatal(err)
	}
	d.cred.Counter = 10
	first, err := login(t, v, d, rp, finder(p))
	if err != nil || first.Cloned {
		t.Fatalf("login at counter 10 = %+v, %v", first, err)
	}
	p.Record = first.Record
	d.cred.Counter = 3 // a copy that was made earlier
	got, err := login(t, v, d, rp, finder(p))
	if err != nil || !got.Cloned {
		t.Errorf("login at counter 3 after 10 = cloned %v, %v; want cloned", got.Cloned, err)
	}
}

func TestARegisteredAuthenticatorIsExcluded(t *testing.T) {
	v := verifier(t)
	d := newDevice(virtualwebauthn.AuthenticatorOptions{})
	p, err := register(t, v, d, rp)
	if err != nil {
		t.Fatal(err)
	}
	options, _, err := v.BeginRegistration(account, []app.Passkey{p})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := virtualwebauthn.ParseAttestationOptions(string(options))
	if err != nil {
		t.Fatal(err)
	}
	if !d.cred.IsExcludedForAttestation(*parsed) {
		t.Errorf("the options do not exclude the registered credential: %s", options)
	}
	if _, _, err := v.BeginRegistration(account, []app.Passkey{{ID: "broken", Record: []byte("not json")}}); err == nil || errors.Is(err, app.ErrPasskeyRejected) {
		t.Errorf("a record that does not decode: %v; want a server-side error", err)
	}
}

func TestTheRelyingPartyIsTheLowerCaseHost(t *testing.T) {
	v, err := webauthn.New("https://Archive.Example.COM", "Archivist")
	if err != nil {
		t.Fatal(err)
	}
	d := newDevice(virtualwebauthn.AuthenticatorOptions{})
	p, err := register(t, v, d, rp)
	if err != nil {
		t.Fatalf("registration at a mixed-case public URL: %v", err)
	}
	if _, err := login(t, v, d, rp, finder(p)); err != nil {
		t.Errorf("login at a mixed-case public URL: %v", err)
	}
}

func TestNewRefusesAddressesWithoutWebAuthn(t *testing.T) {
	for _, ok := range []string{"https://archive.example.com", "https://archive.example.com:8443", "http://localhost:8080"} {
		if _, err := webauthn.New(ok, "Archivist"); err != nil {
			t.Errorf("New(%s): %v", ok, err)
		}
	}
	if _, err := webauthn.New("http://archive.example.com", "Archivist"); !errors.Is(err, webauthn.ErrInsecureOrigin) {
		t.Errorf("New(http://…) = %v; want ErrInsecureOrigin", err)
	}
	for _, bad := range []string{"", "archive.example.com", "ftp://archive.example.com", "https://192.0.2.1", "https://[2001:db8::1]:8443", "://x"} {
		if _, err := webauthn.New(bad, "Archivist"); err == nil {
			t.Errorf("New(%q) succeeded", bad)
		}
	}
}
