package diagnostics

import (
	"errors"
	"testing"
)

func TestParseShortIDRejectsAmbiguousCharacters(t *testing.T) {
	for _, raw := range []string{"ABCDEF12345I", "ABCDEF12345L", "ABCDEF12345O", "ABCDEF12345U"} {
		if _, err := ParseShortID(raw); !errors.Is(err, ErrInvalidShortID) {
			t.Fatalf("ParseShortID(%q) error = %v, want ErrInvalidShortID", raw, err)
		}
	}
}

func TestParseShortIDAcceptsLegacySiloPrefix(t *testing.T) {
	got, err := ParseShortID("silo-abcdef123456")
	if err != nil {
		t.Fatalf("ParseShortID legacy: %v", err)
	}
	if got != "SILO-ABCDEF123456" {
		t.Fatalf("ParseShortID legacy = %q, want SILO-ABCDEF123456", got)
	}
}
