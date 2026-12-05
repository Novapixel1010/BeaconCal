package profile

import (
	"strings"
	"testing"
)

const validKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

func TestFromEnvRequiresEncryptionKey(t *testing.T) {
	_, err := fromLookup(lookup(map[string]string{}))
	if err == nil || !strings.Contains(err.Error(), "BEACONCAL_ENCRYPTION_KEY is required") {
		t.Fatalf("err = %v", err)
	}
	_, err = fromLookup(lookup(map[string]string{"BEACONCAL_ENCRYPTION_KEY": "not-a-key"}))
	if err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("err = %v", err)
	}
}

func TestFromEnvDefaultsAndValidation(t *testing.T) {
	p, err := fromLookup(lookup(map[string]string{"BEACONCAL_ENCRYPTION_KEY": validKey}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Addr != ":8081" || len(p.EncryptionKey) != 32 || p.DefaultTimezone.String() != "UTC" {
		t.Fatalf("unexpected defaults: %+v", p)
	}
	for name, env := range map[string]map[string]string{
		"half admin": {"BEACONCAL_ADMIN_USERNAME": "admin"},
		"bad tz":     {"BEACONCAL_TIMEZONE": "Mars/Base"},
		"bad ttl":    {"BEACONCAL_SESSION_TTL": "-1h"},
	} {
		env["BEACONCAL_ENCRYPTION_KEY"] = validKey
		if _, err := fromLookup(lookup(env)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
