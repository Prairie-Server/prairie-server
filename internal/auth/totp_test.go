package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// The SHA-1 rows of RFC 6238 appendix B, cut to the six digits apps show.
func TestTOTPVectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471",
		1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		now := time.Unix(unix, 0)
		if got := totpCode(key, totpStep(now)); got != want {
			t.Errorf("code at %d = %s, want %s", unix, got, want)
		}
	}
}

func TestMatchTOTP(t *testing.T) {
	key := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	step := totpStep(now)
	for _, tc := range []struct {
		name     string
		code     string
		lastUsed int64
		wantStep int64
		ok       bool
	}{
		{"this step", totpCode(key, step), 0, step, true},
		{"typed with a space", "050 471", 0, step, true},
		{"a slow clock", totpCode(key, step-1), 0, step - 1, true},
		{"a fast clock", totpCode(key, step+1), 0, step + 1, true},
		{"two steps old", totpCode(key, step-2), 0, 0, false},
		{"two steps early", totpCode(key, step+2), 0, 0, false},
		{"already used", totpCode(key, step), step, 0, false},
		{"older than the last used", totpCode(key, step-1), step, 0, false},
		{"newer than the last used", totpCode(key, step+1), step, step + 1, true},
		{"too short", "05047", 0, 0, false},
		{"not digits", "05047a", 0, 0, false},
		{"empty", "", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := matchTOTP(key, tc.code, now, tc.lastUsed)
			if ok != tc.ok || (ok && got != tc.wantStep) {
				t.Fatalf("match = %d, %v; want %d, %v", got, ok, tc.wantStep, tc.ok)
			}
		})
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) == 0 || len(codes) != len(hashes) {
		t.Fatalf("%d codes, %d hashes", len(codes), len(hashes))
	}
	for i, code := range codes {
		for _, typed := range []string{code, strings.ToLower(code), strings.ReplaceAll(code, "-", ""), " " + strings.ReplaceAll(code, "-", " ") + " "} {
			if hash, ok := recoveryCodeHash(typed); !ok || !bytes.Equal(hash, hashes[i]) {
				t.Fatalf("a recovery code typed another way does not match its hash")
			}
		}
	}
	for _, bad := range []string{"", "-", codes[0][1:], codes[0] + "A"} {
		if _, ok := recoveryCodeHash(bad); ok {
			t.Errorf("a malformed code of %d characters was accepted", len(bad))
		}
	}
}

func TestTOTPLockDuration(t *testing.T) {
	for wrong, want := range map[int]time.Duration{
		1: 0, totpWrongCodeLimit - 1: 0, totpWrongCodeLimit: totpLockBase,
		totpWrongCodeLimit + 1: 2 * totpLockBase, totpWrongCodeLimit + 2: 4 * totpLockBase,
		totpWrongCodeLimit + 7: totpLockMax, 1_000_000: totpLockMax,
	} {
		if got := totpLockDuration(wrong); got != want {
			t.Errorf("lock after %d wrong codes = %s, want %s", wrong, got, want)
		}
	}
}

func TestRelyingPartyForURL(t *testing.T) {
	for _, tc := range []struct{ url, id, origin string }{
		{"https://Media.Example.com/prairie/", "media.example.com", "https://media.example.com"},
		{"https://media.example.com:443", "media.example.com", "https://media.example.com"},
		{"https://media.example.com:8443", "media.example.com", "https://media.example.com:8443"},
		{"http://localhost:8080", "localhost", "http://localhost:8080"},
		{"http://media.example.com", "", ""},
		{"https://192.0.2.4", "", ""},
		{"https://[2001:db8::1]:8443", "", ""},
		{"media.example.com", "", ""},
		{"", "", ""},
	} {
		party, ok := relyingPartyForURL(tc.url)
		if ok != (tc.id != "") {
			t.Errorf("%q: passkeys available %v", tc.url, ok)
			continue
		}
		if ok && (party.id != tc.id || party.origin != tc.origin) {
			t.Errorf("%q = %s, %s; want %s, %s", tc.url, party.id, party.origin, tc.id, tc.origin)
		}
	}
}
