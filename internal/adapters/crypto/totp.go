package crypto

import (
	"crypto/rand"
	"encoding/base32"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/hotp"

	"github.com/johnnycube/archivist/internal/app"
)

// TOTP is app.OneTimeCodes: RFC 6238 codes of six digits over HMAC-SHA-1,
// what every authenticator app computes by default. The arithmetic is
// pquerna/otp's HOTP (RFC 4226) at the counter the use case passes.
type TOTP struct{}

var _ app.OneTimeCodes = TOTP{}

// totpSecretBytes is the secret's length: 160 bits, the size of the HMAC's
// output and RFC 4226's recommendation.
const totpSecretBytes = 20

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns 160 random bits in base32 without padding.
func (TOTP) NewSecret() (string, error) {
	b := make([]byte, totpSecretBytes)
	rand.Read(b) // never fails (aborts the program without an entropy source)
	return totpEncoding.EncodeToString(b), nil
}

// Code returns the six digits of secret at step.
func (TOTP) Code(secret string, step int64) (string, error) {
	if step < 0 {
		step = 0
	}
	return hotp.GenerateCodeCustom(secret, uint64(step), hotp.ValidateOpts{
		Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
}
