package crypto

import (
	"encoding/base32"
	"testing"
)

// RFC 6238, appendix B (SHA-1; the eight-digit values cut to six).
func TestTOTPKnownVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for _, tc := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		got, err := TOTP{}.Code(secret, tc.unix/30)
		if err != nil || got != tc.want {
			t.Errorf("Code(at %d) = %q, %v; want %q", tc.unix, got, err, tc.want)
		}
	}
}

func TestTOTPSecrets(t *testing.T) {
	a, err := TOTP{}.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := TOTP{}.NewSecret()
	if a == b {
		t.Fatal("two secrets are the same")
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(a)
	if err != nil || len(raw) != 20 {
		t.Fatalf("secret %q decodes to %d bytes, %v; want 20", a, len(raw), err)
	}
	if code, err := (TOTP{}).Code(a, 1); err != nil || len(code) != 6 {
		t.Errorf("Code of a fresh secret = %q, %v", code, err)
	}
	if _, err := (TOTP{}).Code("not base32 !", 1); err == nil {
		t.Error("a secret that is not base32 gave a code")
	}
}
