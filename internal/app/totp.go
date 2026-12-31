package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// The second factor of the password login (ADR 0021): a time-based one-time
// code (TOTP, RFC 6238) from an authenticator app, or one of the recovery
// codes handed out when it was switched on.
//
// It guards the PASSWORD login only. A login through an identity provider is
// not asked for a code: there the provider vouches for the person, with
// whatever factors it demands. Confirming a sensitive change (Confirmation)
// does not ask for one either — that asks for the password, which a stolen
// session does not have.
const (
	// TOTPStep is the lifetime of one code.
	TOTPStep = 30 * time.Second
	// totpSkew is how many steps before and after the current one are
	// accepted: clocks of phones drift, and typing takes a moment.
	totpSkew = 1
	// totpDigits is the length of a code.
	totpDigits = 6
	// RecoveryCodeCount is how many recovery codes an account gets.
	RecoveryCodeCount = 10
	// recoveryCodeLen is the length of a recovery code without its dash:
	// ten base32 characters, 50 bits.
	recoveryCodeLen = 10
	// MaxSecondFactorFailures bounds wrong codes per account in
	// LoginAttemptWindow, over all clients: whoever gets this far knows the
	// password, and a six-digit code must not be something to guess at the
	// rate the login throttle allows passwords (three of a million codes are
	// valid at any moment). It is checked only after the password verified,
	// so it tells nobody else anything about the account.
	MaxSecondFactorFailures = 10
	// TwoFactorSetupWindow is how long a setup may take from its start to
	// its first code. A pending secret that nobody completed must not stay
	// something a stolen session can guess codes of, at the budget's rate,
	// for as long as it likes.
	TwoFactorSetupWindow = 15 * time.Minute
	// totpIssuer is the name authenticator apps show beside the account.
	totpIssuer = "Archivist"
)

var (
	// ErrSecondFactorRequired is the login's answer to a correct password
	// without a code, for an account that asks for one.
	ErrSecondFactorRequired = errors.New("a code from the authenticator app is required")
	// ErrInvalidSecondFactor is a code that is wrong, expired or used already.
	ErrInvalidSecondFactor = errors.New("the code is wrong, expired or was used already")
	// ErrSecondFactorEnabled refuses a setup while the account already has one.
	ErrSecondFactorEnabled = errors.New("two-factor login is already switched on")
	// ErrSecondFactorOff is returned where a switched-on second factor is
	// needed (new recovery codes) or a setup in progress (TwoFactorEnable).
	ErrSecondFactorOff = errors.New("two-factor login is not switched on")
	// ErrSecondFactorUnavailable is returned when the server was wired
	// without the second factor's ports.
	ErrSecondFactorUnavailable = errors.New("two-factor login is not available on this server")
	// ErrNoPassword refuses a second factor for an account that has no
	// password login to guard.
	ErrNoPassword = errors.New("the account has no password")
)

// TwoFactorEnrolment is what a person needs to add the account to an
// authenticator app: the secret to type, and the same as an otpauth:// URI
// to scan.
type TwoFactorEnrolment struct {
	Secret string
	URI    string
}

// TwoFactorStatus is what the account page shows.
type TwoFactorStatus struct {
	// Available is false when the server has no second factor at all.
	Available bool
	// HasPassword: without a password there is no login a code would guard.
	HasPassword bool
	Enabled     bool
	EnabledAt   time.Time
	// RecoveryCodes is how many unused recovery codes are left.
	RecoveryCodes int
}

func (a AuthService) secondFactorsOn() bool { return a.SecondFactors != nil && a.Codes != nil }

// secondFactor is the login's second step, taken once the password verified:
// nil when u's account asks for no code or code is a good one;
// ErrSecondFactorRequired without a code; ErrInvalidSecondFactor for a wrong
// one; a *TooManyAttemptsError after MaxSecondFactorFailures wrong ones.
func (a AuthService) secondFactor(ctx context.Context, u domain.User, code string) error {
	if a.SecondFactors == nil {
		return nil
	}
	st, ok, err := a.SecondFactors.Get(ctx, u.ID)
	if err != nil {
		return err
	}
	if !ok || !st.Confirmed {
		return nil
	}
	if a.Codes == nil { // wired with half the ports: closed, not open
		return errors.New("second factor: the account has one, the server cannot check codes (Deps.Codes is nil)")
	}
	if normalizeCode(code) == "" {
		return ErrSecondFactorRequired
	}
	return a.throttledCode(ctx, u.ID, func(now time.Time) (bool, error) {
		return a.acceptCode(ctx, u.ID, st, code, now)
	})
}

// throttledCode runs one check of a code for userID behind the account's
// budget of wrong codes. A good code does not reset the budget: the owner
// logging in must not hand whoever else knows the password a fresh one.
// Count and record are two steps, as in LogInGuarded: checks running in
// parallel can overshoot the budget by their number.
func (a AuthService) throttledCode(ctx context.Context, userID string, check func(now time.Time) (bool, error)) error {
	now := clockOrNow(a.Clock)
	key := attemptKey("second-factor", userID)
	if a.Attempts != nil {
		n, oldest, err := a.Attempts.Failures(ctx, key, now, LoginAttemptWindow)
		if err != nil {
			return err
		}
		if n >= MaxSecondFactorFailures {
			return &TooManyAttemptsError{RetryAfter: max(oldest.Add(LoginAttemptWindow).Sub(now), time.Second)}
		}
	}
	ok, err := check(now)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	if a.Attempts != nil {
		if err := a.Attempts.RecordFailure(ctx, key, now); err != nil {
			return err
		}
	}
	return ErrInvalidSecondFactor
}

// acceptCode reports whether code is good for the confirmed secret in st and
// uses it up: a code of the authenticator is accepted once per step and never
// for a step older than one already used; a recovery code once. It is used
// up here, before the session exists: a login that fails after this point (a
// store error) has spent the code.
func (a AuthService) acceptCode(ctx context.Context, userID string, st TOTPState, code string, now time.Time) (bool, error) {
	code = normalizeCode(code)
	if isTOTPCode(code) {
		step, ok, err := a.matchStep(st.Secret, code, now)
		if err != nil || !ok {
			return false, err
		}
		return a.SecondFactors.UseStep(ctx, userID, step)
	}
	if len(code) != recoveryCodeLen {
		return false, nil
	}
	used, err := a.SecondFactors.UseRecoveryCode(ctx, userID, hashRecoveryCode(code), now)
	if err != nil || !used {
		return false, err
	}
	a.audit(ctx, userID, AuditRecoveryCodeUsed, "")
	return true, nil
}

// matchStep finds the step within totpSkew of now whose code is code. Every
// candidate is computed and compared in constant time.
func (a AuthService) matchStep(secret, code string, now time.Time) (step int64, ok bool, err error) {
	current := now.Unix() / int64(TOTPStep/time.Second)
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		want, err := a.Codes.Code(secret, current+d)
		if err != nil {
			return 0, false, err
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			step, ok = current+d, true
		}
	}
	return step, ok, nil
}

// normalizeCode strips what people add when they type a code — spaces, the
// dash of a recovery code, upper case.
func normalizeCode(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(code)))
}

func isTOTPCode(code string) bool {
	if len(code) != totpDigits {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// hashRecoveryCode is what the store keeps of a recovery code. A fast hash
// is enough: the code is random, not chosen by a person.
func hashRecoveryCode(normalized string) string {
	sum := sha256.Sum256([]byte("archivist-recovery-code:" + normalized))
	return hex.EncodeToString(sum[:])
}

// newRecoveryCodes returns RecoveryCodeCount fresh codes as they are shown
// ("abcde-fghij") and the hashes to store.
func newRecoveryCodes() (shown, hashes []string) {
	for range RecoveryCodeCount {
		raw := strings.ToLower(rand.Text()[:recoveryCodeLen]) // base32, 5 bits a character
		shown = append(shown, raw[:recoveryCodeLen/2]+"-"+raw[recoveryCodeLen/2:])
		hashes = append(hashes, hashRecoveryCode(raw))
	}
	return shown, hashes
}

// totpURI is the otpauth:// form of an enrolment (the "Key URI format"
// authenticator apps scan).
func totpURI(email, secret string) string {
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + totpIssuer + ":" + email}
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	u.RawQuery = q.Encode()
	return u.String()
}

// confirmedUser loads userID's account and checks the confirmation of a
// change to its second factor.
func (a AuthService) confirmedUser(ctx context.Context, userID string, confirm Confirmation) (domain.User, error) {
	if !a.secondFactorsOn() {
		return domain.User{}, ErrSecondFactorUnavailable
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !ok {
		return domain.User{}, ErrInvalidCredentials
	}
	if u.PasswordHash == "" {
		return domain.User{}, ErrNoPassword
	}
	return u, a.reauthenticate(ctx, u, confirm)
}

// TwoFactorSetup starts switching the second factor on: it makes a new
// secret, keeps it as pending and returns it for the authenticator app. The
// login asks for no code until TwoFactorEnable has seen one. Starting again
// replaces the pending secret. An account that has a second factor already
// is refused (ErrSecondFactorEnabled) — it is switched off first, which asks
// for the password as this does.
func (a AuthService) TwoFactorSetup(ctx context.Context, userID string, confirm Confirmation) (TwoFactorEnrolment, error) {
	u, err := a.confirmedUser(ctx, userID, confirm)
	if err != nil {
		return TwoFactorEnrolment{}, err
	}
	secret, err := a.Codes.NewSecret()
	if err != nil {
		return TwoFactorEnrolment{}, err
	}
	ok, err := a.SecondFactors.Begin(ctx, userID, secret, clockOrNow(a.Clock))
	if err != nil {
		return TwoFactorEnrolment{}, err
	}
	if !ok {
		return TwoFactorEnrolment{}, ErrSecondFactorEnabled
	}
	return TwoFactorEnrolment{Secret: secret, URI: totpURI(u.Email, secret)}, nil
}

// TwoFactorEnable completes the setup: code proves that the authenticator
// app has the pending secret. From then on the password login asks for a
// code. It returns the recovery codes, which exist in the clear only here.
//
// It takes no Confirmation: only TwoFactorSetup, which does, creates the
// pending secret, and only who saw its answer can compute a code. Wrong codes
// count against the account's budget (MaxSecondFactorFailures) and a setup
// must be completed within TwoFactorSetupWindow, so a stolen session cannot
// guess its way to switching on a factor nobody holds. Sessions that exist
// stay: switching the factor on says nothing about who holds them.
func (a AuthService) TwoFactorEnable(ctx context.Context, userID, code string) ([]string, error) {
	if !a.secondFactorsOn() {
		return nil, ErrSecondFactorUnavailable
	}
	st, ok, err := a.SecondFactors.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if ok && st.Confirmed {
		return nil, ErrSecondFactorEnabled
	}
	if !ok {
		return nil, ErrSecondFactorOff
	}
	if age := clockOrNow(a.Clock).Sub(st.Since); age > TwoFactorSetupWindow || age < 0 {
		// Left unfinished: gone, and to be started again with the password.
		if err := a.SecondFactors.Abandon(ctx, userID); err != nil {
			a.log().Warn("expired two-factor setup not removed", "user", userID, "err", err)
		}
		return nil, ErrSecondFactorOff
	}
	code = normalizeCode(code)
	var step int64
	err = a.throttledCode(ctx, userID, func(now time.Time) (matched bool, err error) {
		if !isTOTPCode(code) {
			return false, nil
		}
		step, matched, err = a.matchStep(st.Secret, code, now)
		return matched, err
	})
	if err != nil {
		return nil, err
	}
	shown, hashes := newRecoveryCodes()
	ok, err = a.SecondFactors.Confirm(ctx, userID, st.Secret, step, hashes, clockOrNow(a.Clock))
	if err != nil {
		return nil, err
	}
	if !ok { // the setup was started again, or completed, meanwhile
		return nil, ErrSecondFactorOff
	}
	a.audit(ctx, userID, AuditTwoFactorEnabled, "")
	return shown, nil
}

// TwoFactorCancel drops a setup that was started and not completed. It
// takes no Confirmation: it removes only what no login depends on yet.
func (a AuthService) TwoFactorCancel(ctx context.Context, userID string) error {
	if !a.secondFactorsOn() {
		return ErrSecondFactorUnavailable
	}
	return a.SecondFactors.Abandon(ctx, userID)
}

// TwoFactorDisable switches the second factor off and discards its recovery
// codes (and a setup in progress). Sessions stay: nothing they rest on changed.
func (a AuthService) TwoFactorDisable(ctx context.Context, userID string, confirm Confirmation) error {
	if _, err := a.confirmedUser(ctx, userID, confirm); err != nil {
		return err
	}
	was, err := a.SecondFactors.Remove(ctx, userID)
	if err != nil {
		return err
	}
	if was {
		a.audit(ctx, userID, AuditTwoFactorDisabled, "")
	}
	return nil
}

// TwoFactorRecoveryCodes replaces the account's recovery codes with new
// ones and returns them; the old ones stop working.
func (a AuthService) TwoFactorRecoveryCodes(ctx context.Context, userID string, confirm Confirmation) ([]string, error) {
	if _, err := a.confirmedUser(ctx, userID, confirm); err != nil {
		return nil, err
	}
	shown, hashes := newRecoveryCodes()
	ok, err := a.SecondFactors.ReplaceRecoveryCodes(ctx, userID, hashes)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrSecondFactorOff
	}
	a.audit(ctx, userID, AuditRecoveryCodesReplaced, "")
	return shown, nil
}

// TwoFactor reports the state of userID's second factor.
func (a AuthService) TwoFactor(ctx context.Context, userID string) (TwoFactorStatus, error) {
	if !a.secondFactorsOn() {
		return TwoFactorStatus{}, nil
	}
	u, ok, err := a.Users.ByID(ctx, userID)
	if err != nil {
		return TwoFactorStatus{}, err
	}
	if !ok {
		return TwoFactorStatus{}, ErrNotFound
	}
	out := TwoFactorStatus{Available: true, HasPassword: u.PasswordHash != ""}
	st, ok, err := a.SecondFactors.Get(ctx, userID)
	if err != nil {
		return TwoFactorStatus{}, err
	}
	if ok && st.Confirmed {
		out.Enabled, out.EnabledAt, out.RecoveryCodes = true, st.ConfirmedAt, st.RecoveryCodes
	}
	return out, nil
}
