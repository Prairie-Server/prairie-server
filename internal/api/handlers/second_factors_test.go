package handlers

import (
	"errors"
	"net/http"
	"testing"

	"github.com/prairie-server/prairie-server/internal/auth"
)

// A refused reset reaches the client as a 403, not a server fault.
func TestSecondFactorResetError(t *testing.T) {
	for _, refusal := range []error{auth.ErrAdminProtected, auth.ErrOwnerProtected, auth.ErrScopedKeyAdminCredentials} {
		got, ok := errors.AsType[*APIError](secondFactorResetError(refusal))
		if !ok || got.Status != http.StatusForbidden {
			t.Errorf("%v became %v, want a 403", refusal, got)
		}
	}
	if err := secondFactorResetError(nil); err != nil {
		t.Errorf("a reset that worked = %v", err)
	}
	if err := secondFactorResetError(auth.ErrNotFound); !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("a missing account = %v, want ErrNotFound", err)
	}
}
