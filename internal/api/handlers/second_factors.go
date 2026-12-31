package handlers

import (
	"context"
	"errors"
	"net/http"

	apimw "github.com/prairie-server/prairie-server/internal/api/middleware"
	"github.com/prairie-server/prairie-server/internal/auth"
	"github.com/prairie-server/prairie-server/internal/ratelimit"
)

// SecondFactorHandler serves two-step sign-in and passkeys
// (docs/architecture/second-factors.md). The account operations are the
// service's own; the methods below replace the ones that open a session or
// need the request's API key scope.
type SecondFactorHandler struct {
	*auth.Service
	sessions *AuthHandler
}

// SecondFactors returns the two-step sign-in and passkey operations.
func (h *AuthHandler) SecondFactors() *SecondFactorHandler {
	return &SecondFactorHandler{Service: h.service, sessions: h}
}

// CompleteSecondFactor answers a password sign-in's second step and opens
// the login session.
func (h *SecondFactorHandler) CompleteSecondFactor(ctx context.Context, answer auth.SecondFactorAnswer) (TokenPairView, error) {
	pair, user, err := h.Service.CompleteSecondFactor(ctx, answer)
	if err != nil {
		return TokenPairView{}, signInError(err)
	}
	return h.sessions.tokenPairView(ctx, pair, user), nil
}

// SignInWithPasskey opens a login session with a passkey alone.
func (h *SecondFactorHandler) SignInWithPasskey(ctx context.Context, in auth.PasskeySignIn) (TokenPairView, error) {
	pair, user, err := h.Service.SignInWithPasskey(ctx, in)
	if err != nil {
		return TokenPairView{}, signInError(err)
	}
	return h.sessions.tokenPairView(ctx, pair, user), nil
}

// ResetSecondFactors removes an account's second factors as an
// administrator. The service applies the rules for setting that account's
// password; this renders their refusals as an account update does.
func (h *SecondFactorHandler) ResetSecondFactors(ctx context.Context, in auth.SecondFactorReset) error {
	in.ScopedKey = apimw.IsScopedAPIKey(ctx)
	return secondFactorResetError(h.Service.ResetSecondFactors(ctx, in))
}

func secondFactorResetError(err error) error {
	if errors.Is(err, auth.ErrScopedKeyAdminCredentials) {
		return apiError(http.StatusForbidden, "insufficient_scope", "A scoped API key may not reset an admin account's two-step sign-in")
	}
	if errors.Is(err, auth.ErrAdminProtected) {
		return apiError(http.StatusForbidden, codeOwnerProtected, "Only the server owner can reset an administrator's two-step sign-in and passkeys")
	}
	return ownerError(err)
}

// signInError maps a refused sign-in to its *APIError. The second-factor
// answers a client acts on (a second step is needed, a challenge has ended,
// a code or passkey was wrong) are returned as they are, for the transport
// to render.
func signInError(err error) error {
	if throttled, ok := errors.AsType[*auth.SignInThrottledError](err); ok {
		return signInThrottledError(throttled)
	}
	if locked, ok := errors.AsType[*auth.SecondFactorLockedError](err); ok {
		e := apiError(http.StatusTooManyRequests, "rate_limited", "Too many wrong authenticator codes for this account. Use a recovery code or a passkey, or try again later.")
		e.RetryAfter = ratelimit.RetryAfterSeconds(locked.RetryAfter)
		return e
	}
	for _, passed := range []error{
		auth.ErrSecondFactorRequired, auth.ErrSecondFactorChallengeInvalid, auth.ErrSecondFactorCodeInvalid,
		auth.ErrPasskeyInvalid, auth.ErrPasskeysUnavailable, auth.ErrSecondFactorsUnavailable,
	} {
		if errors.Is(err, passed) {
			return err
		}
	}
	switch {
	case errors.Is(err, auth.ErrTwoStepNotOn):
		// Turned off while the person was answering: the password sign-in
		// starts over and needs no second step.
		return auth.ErrSecondFactorChallengeInvalid
	case errors.Is(err, auth.ErrInvalidCredentials):
		return apiError(http.StatusUnauthorized, "invalid_credentials", "Invalid username or password")
	case errors.Is(err, auth.ErrUserDisabled):
		return apiError(http.StatusForbidden, "user_disabled", "User account is disabled")
	}
	if apiErr := busyError(err); apiErr != nil {
		return apiErr
	}
	if apiErr := externalSignInError(err); apiErr != nil {
		return apiErr
	}
	return apiError(http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
}
