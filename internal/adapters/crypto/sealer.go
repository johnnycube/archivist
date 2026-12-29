package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Sealer encrypts the secrets the server has to be able to read again (the
// secret of a two-factor login, ADR 0023) before they are stored, with a key
// that is not in the database: AES-256-GCM, a random nonce per value.
//
// A sealed value is "sealed:v1:<key id>:<base64url(nonce ‖ ciphertext)>".
// The key id (the first bytes of the key's SHA-256) says which key opens it,
// so that a key can be replaced: values sealed with a previous key still
// open, and Open reports that they want sealing again.
//
// A Sealer without keys seals nothing — Seal returns the value as it is —
// and opens only what was never sealed.
type Sealer struct {
	keys []sealKey // keys[0] seals; all of them open
}

type sealKey struct {
	id   string
	aead cipher.AEAD
}

const sealPrefix = "sealed:v1:"

// SealKeyBytes is the length of a key.
const SealKeyBytes = 32

// ErrSealKey is Open's error for a sealed value none of the keys opens: the
// key is missing or another one, or the value was changed or moved.
var ErrSealKey = errors.New("a stored secret is sealed and cannot be opened with the configured key")

// NewSealer returns a Sealer that seals with current and also opens what
// previous sealed. Each key is 32 bytes in base64 (`openssl rand -base64
// 32`); empty strings are skipped, so NewSealer("") seals nothing.
func NewSealer(current string, previous ...string) (*Sealer, error) {
	if current == "" && strings.Join(previous, "") != "" {
		return nil, errors.New("a previous key without a current one")
	}
	s := &Sealer{}
	for _, encoded := range append([]string{current}, previous...) {
		if encoded == "" {
			continue
		}
		k, err := newSealKey(encoded)
		if err != nil {
			return nil, err
		}
		s.keys = append(s.keys, k)
	}
	return s, nil
}

// newSealKey decodes one key. Its errors never repeat the key.
func newSealKey(encoded string) (sealKey, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(encoded); err != nil {
			return sealKey{}, errors.New("a key is not base64")
		}
	}
	if len(raw) != SealKeyBytes {
		return sealKey{}, fmt.Errorf("a key is %d bytes; want %d (openssl rand -base64 32)", len(raw), SealKeyBytes)
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return sealKey{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return sealKey{}, err
	}
	sum := sha256.Sum256(raw)
	return sealKey{id: hex.EncodeToString(sum[:4]), aead: aead}, nil
}

// KeyID is the id of the key that seals ("" without one): what a sealed
// value carries after "sealed:v1:". It is no secret — it is in every value.
func (s *Sealer) KeyID() string {
	if !s.Enabled() {
		return ""
	}
	return s.keys[0].id
}

// Enabled reports whether the Sealer has a key to seal with.
func (s *Sealer) Enabled() bool { return s != nil && len(s.keys) > 0 }

// Sealed reports whether stored is a sealed value.
func Sealed(stored string) bool { return strings.HasPrefix(stored, sealPrefix) }

// Seal encrypts plain. bound is authenticated with it and has to be given
// to Open again: the id of the row's owner, so that a sealed value copied
// into another user's row does not open there.
func (s *Sealer) Seal(plain, bound string) (string, error) {
	if !s.Enabled() {
		return plain, nil
	}
	k := s.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := k.aead.Seal(nonce, nonce, []byte(plain), []byte(bound))
	return sealPrefix + k.id + ":" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open returns the plain value of stored. current is false when stored
// should be sealed again: it was never sealed although there is a key, or
// was sealed with a previous key. ErrSealKey when it does not open.
func (s *Sealer) Open(stored, bound string) (plain string, current bool, err error) {
	if !Sealed(stored) {
		return stored, !s.Enabled(), nil
	}
	id, body, ok := strings.Cut(strings.TrimPrefix(stored, sealPrefix), ":")
	raw, decodeErr := base64.RawURLEncoding.DecodeString(body)
	if !ok || decodeErr != nil || s == nil {
		return "", false, ErrSealKey
	}
	for i, k := range s.keys {
		if k.id != id || len(raw) < k.aead.NonceSize() {
			continue
		}
		n := k.aead.NonceSize()
		out, err := k.aead.Open(nil, raw[:n], raw[n:], []byte(bound))
		if err != nil {
			continue // another key may share the id (4 bytes); it is the one that opens
		}
		return string(out), i == 0, nil
	}
	return "", false, ErrSealKey
}
