package auth

import (
	"testing"

	"github.com/prairie-server/prairie-server/internal/appkeys"
)

func newAppPublicKey(t *testing.T) appkeys.PublicKey {
	t.Helper()
	return newTestKey(t).pub
}
