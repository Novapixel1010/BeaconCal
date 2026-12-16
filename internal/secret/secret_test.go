package secret

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, KeySize) }

func TestParseKey(t *testing.T) {
	k := testKey(7)
	for _, s := range []string{
		base64.StdEncoding.EncodeToString(k),
		base64.RawURLEncoding.EncodeToString(k),
		hex.EncodeToString(k),
		"  " + base64.StdEncoding.EncodeToString(k) + "\n",
	} {
		got, err := ParseKey(s)
		if err != nil || !bytes.Equal(got, k) {
			t.Errorf("ParseKey(%q) = %x, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "short", base64.StdEncoding.EncodeToString(testKey(1)[:16]), "zz" + strings.Repeat("0", 62)} {
		if _, err := ParseKey(s); err == nil {
			t.Errorf("ParseKey(%q) succeeded, want error", s)
		}
	}
}

func TestEncryptDecrypt(t *testing.T) {
	kr, err := NewKeyring(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := kr.Encrypt("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "hunter2") || !strings.HasPrefix(enc, "v1:") {
		t.Fatalf("unexpected ciphertext %q", enc)
	}
	enc2, _ := kr.Encrypt("hunter2")
	if enc == enc2 {
		t.Error("encryption must use a random nonce")
	}
	if got, err := kr.Decrypt(enc); err != nil || got != "hunter2" {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}
	if empty, _ := kr.Encrypt(""); empty != "" {
		t.Error("empty plaintext should encrypt to empty string")
	}

	// Tampering and a different key must both fail authentication.
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, "v1:"))
	raw[len(raw)-1] ^= 1
	if _, err := kr.Decrypt("v1:" + base64.StdEncoding.EncodeToString(raw)); err != ErrDecrypt {
		t.Errorf("tampered ciphertext: err = %v", err)
	}
	other, _ := NewKeyring(testKey(2))
	if _, err := other.Decrypt(enc); err != ErrDecrypt {
		t.Errorf("wrong key: err = %v", err)
	}
	if _, err := kr.Decrypt("plaintext"); err != ErrDecrypt {
		t.Errorf("unprefixed: err = %v", err)
	}
}

func TestAPIKey(t *testing.T) {
	key, prefix, err := NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, "bcal_") || strings.HasPrefix(key, "bcal_ro_") || !strings.HasPrefix(key, prefix) || len(prefix) != len("bcal_")+8 {
		t.Fatalf("key %q prefix %q", key, prefix)
	}
	if !LooksLikeAPIKey(key) {
		t.Error("generated key should look like an API key")
	}
	// Keys issued before write access existed keep working.
	if legacy := "bcal_ro_" + key[5:]; !LooksLikeAPIKey(legacy) {
		t.Error("legacy bcal_ro_ keys should still be accepted")
	}
	for _, bad := range []string{"", "bcal_", "bcal_ro_", "bcal_ro_short", "other_" + key[5:], key + "!"} {
		if LooksLikeAPIKey(bad) {
			t.Errorf("LooksLikeAPIKey(%q) = true", bad)
		}
	}
	key2, _, _ := NewAPIKey()
	if key == key2 {
		t.Error("keys must be random")
	}
	kr, _ := NewKeyring(testKey(3))
	if kr.HashToken(key) == kr.HashToken(key2) || kr.HashToken(key) != kr.HashToken(key) {
		t.Error("HashToken must be deterministic and distinct")
	}
	kr2, _ := NewKeyring(testKey(4))
	if kr.HashToken(key) == kr2.HashToken(key) {
		t.Error("HashToken must be keyed")
	}
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Error("password hashes must be salted")
	}
	if !CheckPassword(h, "correct horse battery") {
		t.Error("correct password rejected")
	}
	if CheckPassword(h, "wrong") || CheckPassword("", "anything") {
		t.Error("wrong password accepted")
	}
}

func TestVisitorToken(t *testing.T) {
	kr, _ := NewKeyring(testKey(5))
	now := time.Unix(1_800_000_000, 0)
	tok := kr.SignVisitorToken(3, now.Add(time.Hour))
	if !kr.VerifyVisitorToken(tok, 3, now) {
		t.Fatal("valid token rejected")
	}
	if kr.VerifyVisitorToken(tok, 4, now) {
		t.Error("token for an old password version accepted")
	}
	if kr.VerifyVisitorToken(tok, 3, now.Add(2*time.Hour)) {
		t.Error("expired token accepted")
	}
	other, _ := NewKeyring(testKey(6))
	if other.VerifyVisitorToken(tok, 3, now) {
		t.Error("token from another key accepted")
	}
	forged := strings.Replace(tok, "v3.", "v4.", 1)
	if kr.VerifyVisitorToken(forged, 4, now) || kr.VerifyVisitorToken("", 3, now) || kr.VerifyVisitorToken("garbage", 3, now) {
		t.Error("forged token accepted")
	}
}
