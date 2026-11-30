package notifications

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/secret"
)

type emailVerificationServiceStore struct {
	calls   int
	intent  EmailVerificationIntent
	receipt EmailVerificationReceipt
	err     error
}

func (f *emailVerificationServiceStore) QueueVerification(_ context.Context, in EmailVerificationIntent, _ *secret.Cipher) (EmailVerificationReceipt, error) {
	f.calls++
	f.intent = in
	return f.receipt, f.err
}
