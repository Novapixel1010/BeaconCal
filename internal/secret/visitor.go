package secret

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Visitor tokens are stateless: "v<version>.<expiry-unix>.<mac>". They are
// bound to the visitor password version, so changing or disabling the
// password invalidates every token issued before.

func (k *Keyring) visitorMAC(payload string) string {
	m := hmac.New(sha256.New, k.hmacKey)
	m.Write([]byte("beaconcal/visitor-session/v1\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// SignVisitorToken issues a visitor session token for the given password version.
func (k *Keyring) SignVisitorToken(version int64, expires time.Time) string {
	payload := "v" + strconv.FormatInt(version, 10) + "." + strconv.FormatInt(expires.Unix(), 10)
	return payload + "." + k.visitorMAC(payload)
}

// VerifyVisitorToken reports whether token is authentic, unexpired at now,
// and issued for the current password version.
func (k *Keyring) VerifyVisitorToken(token string, version int64, now time.Time) bool {
	if len(token) > 200 {
		return false
	}
	i := strings.LastIndexByte(token, '.')
	if i < 0 {
		return false
	}
	payload, mac := token[:i], token[i+1:]
	if !hmac.Equal([]byte(mac), []byte(k.visitorMAC(payload))) {
		return false
	}
	ver, exp, ok := strings.Cut(strings.TrimPrefix(payload, "v"), ".")
	if !ok {
		return false
	}
	v, err1 := strconv.ParseInt(ver, 10, 64)
	e, err2 := strconv.ParseInt(exp, 10, 64)
	return err1 == nil && err2 == nil && v == version && now.Unix() < e
}
