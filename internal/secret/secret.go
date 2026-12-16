// Package secret contains BeaconCal's cryptographic helpers: AES-256-GCM
// encryption of stored credentials, bcrypt password hashing, and generation
// and keyed hashing of API keys and session tokens.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// KeySize is the required encryption key length (AES-256).
const KeySize = 32

// ParseKey decodes a 32-byte key given as base64 (standard or URL-safe,
// padded or not) or as 64 hex characters.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) == 2*KeySize {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != KeySize {
				return nil, fmt.Errorf("decoded key is %d bytes, want %d", len(b), KeySize)
			}
			return b, nil
		}
	}
	return nil, errors.New("must be 32 bytes encoded as base64 or 64 hex characters")
}

// Keyring holds the keys derived from the instance encryption key.
type Keyring struct {
	aead    cipher.AEAD
	hmacKey []byte
}

// NewKeyring builds a Keyring from the 32-byte master key. The AES key and
// the HMAC key are derived with HKDF so they are independent of each other.
func NewKeyring(master []byte) (*Keyring, error) {
	if len(master) != KeySize {
		return nil, fmt.Errorf("encryption key must be %d bytes", KeySize)
	}
	encKey, err := hkdf.Key(sha256.New, master, nil, "beaconcal/caldav-password/v1", KeySize)
	if err != nil {
		return nil, err
	}
	macKey, err := hkdf.Key(sha256.New, master, nil, "beaconcal/token-hash/v1", KeySize)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Keyring{aead: aead, hmacKey: macKey}, nil
}

const encPrefix = "v1:"

// Encrypt seals plaintext with AES-256-GCM and returns "v1:" + base64(nonce|ciphertext).
// An empty plaintext encrypts to the empty string.
func (k *Keyring) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := k.aead.Seal(nonce, nonce, []byte(plaintext), []byte(encPrefix))
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// ErrDecrypt is returned when a stored secret cannot be authenticated, which
// usually means BEACONCAL_ENCRYPTION_KEY changed since it was saved.
var ErrDecrypt = errors.New("stored secret could not be decrypted (was BEACONCAL_ENCRYPTION_KEY changed?)")

// Decrypt reverses Encrypt.
func (k *Keyring) Decrypt(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, encPrefix) {
		return "", ErrDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil || len(raw) < k.aead.NonceSize() {
		return "", ErrDecrypt
	}
	nonce, ct := raw[:k.aead.NonceSize()], raw[k.aead.NonceSize():]
	pt, err := k.aead.Open(nil, nonce, ct, []byte(encPrefix))
	if err != nil {
		return "", ErrDecrypt
	}
	return string(pt), nil
}

// HashToken returns the hex HMAC-SHA256 of a high-entropy token (API key or
// session token). Only this hash is stored.
func (k *Keyring) HashToken(token string) string {
	m := hmac.New(sha256.New, k.hmacKey)
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

// APIKeyPrefix marks BeaconCal API keys.
//
// Keys created before write access existed start with "bcal_ro_"; they still
// match this prefix and remain valid. The prefix does not encode the key's
// permissions, which are stored server-side and can be changed.
const APIKeyPrefix = "bcal_"

// apiKeyDisplayLen is how many characters of the key (including the prefix)
// are kept for display, e.g. "bcal_Ab12Cd34".
const apiKeyDisplayLen = len(APIKeyPrefix) + 8

// NewAPIKey returns a new random API key and its displayable prefix.
func NewAPIKey() (key, displayPrefix string, err error) {
	body, err := randomToken(32)
	if err != nil {
		return "", "", err
	}
	key = APIKeyPrefix + body
	return key, key[:apiKeyDisplayLen], nil
}

// LooksLikeAPIKey reports whether s has the shape of a BeaconCal API key.
func LooksLikeAPIKey(s string) bool {
	if !strings.HasPrefix(s, APIKeyPrefix) || len(s) < apiKeyDisplayLen+16 || len(s) > 128 {
		return false
	}
	for _, c := range s[len(APIKeyPrefix):] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// NewSessionToken returns a random opaque session token.
func NewSessionToken() (string, error) { return randomToken(32) }

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// bcryptCost is the work factor for admin password hashes.
const bcryptCost = 12

// HashPassword hashes a password with bcrypt (salted).
func HashPassword(password string) (string, error) {
	if len(password) > 72 {
		return "", errors.New("password must be at most 72 bytes")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return string(h), err
}

// dummyHash is compared against when a username does not exist so that the
// response time does not reveal whether the account exists.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("beaconcal-timing-equalizer"), bcryptCost)

// CheckPassword verifies password against hash in constant time. If hash is
// empty (unknown user) a dummy comparison is still performed and false is
// returned.
func CheckPassword(hash, password string) bool {
	if hash == "" {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
