package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 authenticator apps use HMAC-SHA1.
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpSecretBytes = 20
	totpPeriod      = 30 * time.Second
	totpDigits      = 6
	totpModulus     = 1_000_000
	// totpSkewSteps is how many periods either side of now a code is accepted
	// for, so a phone clock that is slightly off still works.
	totpSkewSteps = 1

	recoveryCodeCount = 10
	recoveryCodeBytes = 10
	recoveryCodeGroup = 4
)

var unpaddedBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() ([]byte, error) {
	secret := make([]byte, totpSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generating authenticator secret: %w", err)
	}
	return secret, nil
}

func totpStep(at time.Time) int64 {
	return at.Unix() / int64(totpPeriod/time.Second)
}

// totpCode is the RFC 6238 code for one time step.
func totpCode(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step)) //nolint:gosec // Steps are positive.
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, value%totpModulus)
}

// matchTOTP finds the time step a code belongs to. A step at or before lastUsed
// never matches, so a code that was seen in use can't be used again.
func matchTOTP(secret []byte, code string, now time.Time, lastUsed int64) (int64, bool) {
	code = normalizeTOTPCode(code)
	if len(code) != totpDigits {
		return 0, false
	}
	current := totpStep(now)
	for step := current - totpSkewSteps; step <= current+totpSkewSteps; step++ {
		if step <= lastUsed {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(totpCode(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// normalizeTOTPCode drops the spaces that apps show in the middle of a code.
func normalizeTOTPCode(code string) string {
	return strings.Join(strings.Fields(code), "")
}

// totpProvisioningURI is what an authenticator app reads from the QR code.
func totpProvisioningURI(secret []byte, issuer, account string) string {
	// Apps split the label at the first colon.
	issuer = strings.TrimSpace(strings.ReplaceAll(issuer, ":", " "))
	// Some apps show "+" literally, so spaces are written as %20.
	escaped := strings.ReplaceAll(url.QueryEscape(issuer), "+", "%20")
	return fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d",
		escaped, url.PathEscape(account), unpaddedBase32.EncodeToString(secret), escaped,
		totpDigits, int(totpPeriod/time.Second))
}

// newRecoveryCodes returns the codes to show once and the hashes to keep. A code
// carries 80 random bits, so a plain SHA-256 can't be searched.
func newRecoveryCodes() (codes []string, hashes [][]byte, err error) {
	for range recoveryCodeCount {
		raw := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("generating recovery codes: %w", err)
		}
		plain := strings.ToLower(unpaddedBase32.EncodeToString(raw))
		var groups []string
		for start := 0; start < len(plain); start += recoveryCodeGroup {
			groups = append(groups, plain[start:start+recoveryCodeGroup])
		}
		code := strings.Join(groups, "-")
		hash, _ := recoveryCodeHash(code)
		codes = append(codes, code)
		hashes = append(hashes, hash)
	}
	return codes, hashes, nil
}

// recoveryCodeHash accepts a code however it was typed: any case, with or
// without the dashes.
func recoveryCodeHash(code string) ([]byte, bool) {
	plain := strings.ToUpper(strings.Join(strings.FieldsFunc(code, func(r rune) bool {
		return r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}), ""))
	// The decoder ignores a stray last character, so the length is checked first.
	if len(plain) != unpaddedBase32.EncodedLen(recoveryCodeBytes) {
		return nil, false
	}
	raw, err := unpaddedBase32.DecodeString(plain)
	if err != nil {
		return nil, false
	}
	sum := sha256.Sum256(raw)
	return sum[:], true
}
