package apiv2

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/prairie-server/prairie-server/internal/api/handlers"
	"github.com/prairie-server/prairie-server/internal/auth"
)

// fakeSecondFactors answers every second-factor call with fixed values, or
// with err. It records who changed an account and what a sign-in sent.
type fakeSecondFactors struct {
	err     error
	actors  *[]auth.SecondFactorActor
	answers *[]auth.SecondFactorAnswer
	resets  *[]auth.SecondFactorReset
}

var fakeFactorTime = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func (f fakeSecondFactors) change(actor auth.SecondFactorActor) error {
	if f.actors != nil {
		*f.actors = append(*f.actors, actor)
	}
	return f.err
}

func fakeSecondFactorTokens() handlers.TokenPairView {
	return handlers.TokenPairView{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", ExpiresIn: 3600,
		User: handlers.UserView{ID: 2, Username: "alice", Role: "user"}}
}

func fakeAssertion() *protocol.CredentialAssertion {
	return &protocol.CredentialAssertion{Response: protocol.PublicKeyCredentialRequestOptions{
		Challenge: protocol.URLEncodedBase64("synthetic-challenge"), RelyingPartyID: "prairie.example.test",
		Timeout: 300000, UserVerification: protocol.VerificationRequired,
	}}
}

func (f fakeSecondFactors) CompleteSecondFactor(_ context.Context, answer auth.SecondFactorAnswer) (handlers.TokenPairView, error) {
	if f.answers != nil {
		*f.answers = append(*f.answers, answer)
	}
	if f.err != nil {
		return handlers.TokenPairView{}, f.err
	}
	return fakeSecondFactorTokens(), nil
}

func (f fakeSecondFactors) SecondStepPasskeyOptions(context.Context, string) (*protocol.CredentialAssertion, error) {
	return fakeAssertion(), f.err
}

func (f fakeSecondFactors) PasskeysAvailable(context.Context) (string, error) {
	return "prairie.example.test", f.err
}

func (f fakeSecondFactors) BeginPasskeySignIn(context.Context) (*auth.PasskeySignInOptions, error) {
	return &auth.PasskeySignInOptions{Challenge: "sign-in-challenge", ExpiresAt: fakeFactorTime, Options: fakeAssertion()}, f.err
}

func (f fakeSecondFactors) SignInWithPasskey(context.Context, auth.PasskeySignIn) (handlers.TokenPairView, error) {
	if f.err != nil {
		return handlers.TokenPairView{}, f.err
	}
	return fakeSecondFactorTokens(), nil
}

func (f fakeSecondFactors) SecondFactorsOf(context.Context, int) (*auth.SecondFactorStatus, error) {
	since := fakeFactorTime
	return &auth.SecondFactorStatus{Allowed: true, TOTPAvailable: true, TwoStepOn: true, TwoStepSince: &since, RecoveryCodesLeft: 9,
		RelyingPartyID: "prairie.example.test",
		Passkeys:       []auth.Passkey{{ID: "7c0f4a2e-3a51-4a53-9d5e-0d7b7c1f0001", Name: "Laptop", CreatedAt: fakeFactorTime, LastUsedAt: &since, Usable: true}},
	}, f.err
}

func (f fakeSecondFactors) BeginTOTP(_ context.Context, actor auth.SecondFactorActor) (*auth.TOTPSetup, error) {
	return &auth.TOTPSetup{Secret: "SYNTHETICSECRET", URI: "otpauth://totp/Prairie:alice?secret=SYNTHETICSECRET&issuer=Prairie"}, f.change(actor)
}

func (f fakeSecondFactors) ConfirmTOTP(_ context.Context, actor auth.SecondFactorActor, _ string) ([]string, error) {
	return []string{"AAAA-BBBB-CCCC-DDDD"}, f.change(actor)
}

func (f fakeSecondFactors) RegenerateRecoveryCodes(_ context.Context, actor auth.SecondFactorActor) ([]string, error) {
	return []string{"EEEE-FFFF-GGGG-HHHH"}, f.change(actor)
}

func (f fakeSecondFactors) RemoveTOTP(_ context.Context, actor auth.SecondFactorActor) error {
	return f.change(actor)
}

func (f fakeSecondFactors) BeginPasskeyRegistration(_ context.Context, actor auth.SecondFactorActor) (*auth.PasskeyRegistration, error) {
	return &auth.PasskeyRegistration{Challenge: "registration-challenge", ExpiresAt: fakeFactorTime, Options: &protocol.CredentialCreation{
		Response: protocol.PublicKeyCredentialCreationOptions{Challenge: protocol.URLEncodedBase64("synthetic-challenge"),
			RelyingParty: protocol.RelyingPartyEntity{CredentialEntity: protocol.CredentialEntity{Name: "Prairie"}, ID: "prairie.example.test"}},
	}}, f.change(actor)
}

func (f fakeSecondFactors) FinishPasskeyRegistration(_ context.Context, actor auth.SecondFactorActor, _, name string, _ []byte) (*auth.Passkey, error) {
	return &auth.Passkey{ID: "7c0f4a2e-3a51-4a53-9d5e-0d7b7c1f0002", Name: name, CreatedAt: fakeFactorTime, Usable: true}, f.change(actor)
}

func (f fakeSecondFactors) RenamePasskey(_ context.Context, actor auth.SecondFactorActor, _, _ string) error {
	return f.change(actor)
}

func (f fakeSecondFactors) RemovePasskey(_ context.Context, actor auth.SecondFactorActor, _ string) error {
	return f.change(actor)
}

func (f fakeSecondFactors) ResetSecondFactors(_ context.Context, reset auth.SecondFactorReset) error {
	if f.resets != nil {
		*f.resets = append(*f.resets, reset)
	}
	return f.err
}

const testPasskeyPath = "/api/v2/account/passkeys/7c0f4a2e-3a51-4a53-9d5e-0d7b7c1f0001"

var accountFactorChanges = []struct {
	name, method, path, body string
	status                   int
}{
	{"begin two-step", http.MethodPost, "/api/v2/account/second-factors/totp", `{"current_password":"margin fossil"}`, http.StatusOK},
	{"confirm two-step", http.MethodPost, "/api/v2/account/second-factors/totp/confirm", `{"code":"123456"}`, http.StatusOK},
	{"remove two-step", http.MethodPost, "/api/v2/account/second-factors/totp/remove", `{"current_password":"margin fossil"}`, http.StatusNoContent},
	{"replace codes", http.MethodPost, "/api/v2/account/second-factors/recovery-codes", `{"current_password":"margin fossil"}`, http.StatusOK},
	{"passkey options", http.MethodPost, "/api/v2/account/passkeys/options", `{"current_password":"margin fossil"}`, http.StatusOK},
	{"create passkey", http.MethodPost, "/api/v2/account/passkeys", `{"challenge":"c","name":"Laptop","passkey":{"id":"x"}}`, http.StatusCreated},
	{"rename passkey", http.MethodPut, testPasskeyPath + "/name", `{"name":"Phone"}`, http.StatusNoContent},
	{"remove passkey", http.MethodPost, testPasskeyPath + "/remove", `{"current_password":"margin fossil"}`, http.StatusNoContent},
}

// Every change to how an account signs in is refused before the service
// unless the account's own login session makes it as the verified main
// profile. Regression guard: another household profile, an app key or an API
// key turning off or taking over the shared account's second step.
func TestSecondFactorChangesNeedTheMainProfile(t *testing.T) {
	for _, change := range accountFactorChanges {
		t.Run(change.name, func(t *testing.T) {
			run := func(headers map[string]string, credential error) (int, string, int) {
				var actors []auth.SecondFactorActor
				deps := appKeyDeps(&fakeAppKeys{enabled: true, credentialErr: credential})
				deps.SecondFactors = fakeSecondFactors{actors: &actors}
				rec := do(t, newTestHandler(t, deps), change.method, change.path, change.body, headers)
				return rec.Code, rec.Body.String(), len(actors)
			}
			if code, body, calls := run(mainProfile(memberToken), nil); code != change.status || calls != 1 {
				t.Fatalf("main profile: %d %s, %d service calls, want %d and one", code, body, calls, change.status)
			}
			for name, refused := range map[string]struct {
				headers    map[string]string
				credential error
			}{
				"signed out":              {},
				"another profile":         {headers: with(bearer(householdToken), "X-Profile-Id", "p-kid")},
				"no profile":              {headers: bearer(memberToken)},
				"API key":                 {headers: with(bearer(apiKeyToken), "X-Profile-Id", "p-primary")},
				"another app's session":   {headers: mainProfile(memberToken), credential: auth.ErrSessionNotAllowed},
				"temporary password only": {headers: mainProfile(temporaryPasswordToken)},
			} {
				if code, body, calls := run(refused.headers, refused.credential); code < 400 || code >= 500 || calls != 0 {
					t.Errorf("%s: %d %s, %d service calls, want a refusal before the service", name, code, body, calls)
				}
			}
		})
	}
}

// getSecondFactors answers allowed only to a caller the changes accept, so a
// page never offers a button the server refuses.
func TestSecondFactorsAllowed(t *testing.T) {
	for name, tc := range map[string]struct {
		headers map[string]string
		demo    bool
		want    string
	}{
		"main profile":    {headers: mainProfile(memberToken), want: `"allowed":true`},
		"another profile": {headers: with(bearer(householdToken), "X-Profile-Id", "p-kid"), want: `"allowed":false`},
		"demo mode":       {headers: mainProfile(memberToken), demo: true, want: `"allowed":false`},
	} {
		t.Run(name, func(t *testing.T) {
			deps := appKeyDeps(&fakeAppKeys{enabled: true})
			deps.SecondFactors = fakeSecondFactors{}
			deps.DemoSettings = fakeSettings{demo: tc.demo}
			rec := do(t, newTestHandler(t, deps), http.MethodGet, "/api/v2/account/second-factors", "", tc.headers)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("%d %s, want %s", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

// A second step carries exactly one answer. Regression guard: a request with
// two answers spending a guess on each, or one with none reaching the service.
func TestCompleteSecondFactorTakesOneAnswer(t *testing.T) {
	const path = "/api/v2/auth/login/second-factor"
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"challenge":"c","totp_code":"123456"}`, true},
		{`{"challenge":"c","recovery_code":"AAAA-BBBB-CCCC-DDDD"}`, true},
		{`{"challenge":"c","passkey":{"id":"x"}}`, true},
		{`{"challenge":"c"}`, false},
		{`{"challenge":"c","totp_code":"123456","recovery_code":"AAAA-BBBB-CCCC-DDDD"}`, false},
	} {
		var answers []auth.SecondFactorAnswer
		deps := pilotDeps(nil, nil)
		deps.SecondFactors = fakeSecondFactors{answers: &answers}
		rec := do(t, newTestHandler(t, deps), http.MethodPost, path, tc.body, nil)
		if tc.ok != (rec.Code == http.StatusOK) || tc.ok != (len(answers) == 1) {
			t.Errorf("%s: %d %s, %d answers reached the service", tc.body, rec.Code, rec.Body.String(), len(answers))
		}
		if !tc.ok {
			requireProblem(t, rec, TypeValidationFailed)
		}
	}
}

// Each refusal keeps the type an app acts on.
func TestSecondStepProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want ProblemType
	}{
		"ended challenge": {auth.ErrSecondFactorChallengeInvalid, TypeChallengeInvalid},
		"wrong code":      {auth.ErrSecondFactorCodeInvalid, TypeValidationFailed},
		"locked":          {&handlers.APIError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "Too many wrong codes", RetryAfter: 900}, TypeRateLimited},
		"failure":         {errStore, TypeInternalError},
	} {
		t.Run(name, func(t *testing.T) {
			deps := pilotDeps(nil, nil)
			deps.SecondFactors = fakeSecondFactors{err: tc.err}
			rec := do(t, newTestHandler(t, deps), http.MethodPost, "/api/v2/auth/login/second-factor", `{"challenge":"c","totp_code":"123456"}`, nil)
			requireProblem(t, rec, tc.want)
			if tc.want == TypeRateLimited && rec.Header().Get("Retry-After") != "900" {
				t.Fatalf("Retry-After %q, want 900", rec.Header().Get("Retry-After"))
			}
		})
	}
}

// Too many wrong codes while setting two-step sign-in up is a refusal the
// client can wait out, not a server fault.
func TestConfirmTwoStepSetupLocked(t *testing.T) {
	deps := appKeyDeps(&fakeAppKeys{enabled: true})
	deps.SecondFactors = fakeSecondFactors{err: &auth.SecondFactorLockedError{RetryAfter: 15 * time.Minute}}
	rec := do(t, newTestHandler(t, deps), http.MethodPost, "/api/v2/account/second-factors/totp/confirm", `{"code":"123456"}`, mainProfile(memberToken))
	requireProblem(t, rec, TypeRateLimited)
	if got := rec.Header().Get("Retry-After"); got != "900" {
		t.Fatalf("Retry-After %q, want 900", got)
	}
}

// Only an administrator reaches the reset.
func TestResetAdminAccountSecondFactors(t *testing.T) {
	const path = "/api/v2/admin/users/2/second-factors"
	var resets []auth.SecondFactorReset
	deps := appKeyDeps(&fakeAppKeys{enabled: true})
	deps.SecondFactors = fakeSecondFactors{resets: &resets}
	h := newTestHandler(t, deps)
	requireProblem(t, do(t, h, http.MethodDelete, path, "", mainProfile(memberToken)), TypePermissionDenied)
	if len(resets) != 0 {
		t.Fatalf("a member's reset reached the service: %+v", resets)
	}
	if rec := do(t, h, http.MethodDelete, path, "", bearer(adminToken)); rec.Code != http.StatusNoContent || len(resets) != 1 || resets[0].UserID != 2 {
		t.Fatalf("%d %s, resets %+v", rec.Code, rec.Body.String(), resets)
	}
}

// secondFactorFixtureCases are the shapes the web app and the clients decode.
func secondFactorFixtureCases() []fixtureCase {
	ok := []string{"Content-Type", "Cache-Control"}
	return []fixtureCase{
		{name: "complete_second_factor_ok", operationID: "completeSecondFactor",
			scenario: "The second step of a password sign-in, answered with an authenticator code: the same token pair login gives.",
			method:   http.MethodPost, path: "/api/v2/auth/login/second-factor", body: `{"challenge":"synthetic-challenge","totp_code":"123456"}`,
			status: http.StatusOK, assertHeaders: ok, schema: "#/components/schemas/TokenPair"},
		{name: "complete_second_factor_two_answers", operationID: "completeSecondFactor",
			scenario: "A second step carries exactly one of totp_code, recovery_code and passkey.",
			method:   http.MethodPost, path: "/api/v2/auth/login/second-factor", body: `{"challenge":"synthetic-challenge","totp_code":"123456","recovery_code":"AAAA-BBBB-CCCC-DDDD"}`,
			status: http.StatusUnprocessableEntity, assertHeaders: ok, schema: "#/components/schemas/Problem"},
		{name: "create_passkey_sign_in_options_ok", operationID: "createPasskeySignInOptions",
			scenario: "The options a signed-out client passes to the platform's passkey prompt, and the challenge it sends back.",
			method:   http.MethodPost, path: "/api/v2/auth/passkeys/options",
			status: http.StatusOK, assertHeaders: ok, schema: "#/components/schemas/PasskeySignInOptions"},
		{name: "get_passkey_capability_ok", operationID: "getPasskeyCapability",
			scenario: "Whether the sign-in page offers passkeys, and for which domain.",
			method:   http.MethodGet, path: "/api/v2/auth/passkeys/capability",
			status: http.StatusOK, assertHeaders: ok, schema: "#/components/schemas/PasskeyCapability"},
		{name: "get_second_factors_ok", operationID: "getSecondFactors",
			scenario: "The account page: two-step sign-in on, nine recovery codes left and one passkey.",
			method:   http.MethodGet, path: "/api/v2/account/second-factors", headers: bearer(adminToken),
			status: http.StatusOK, assertHeaders: ok, schema: "#/components/schemas/SecondFactors"},
	}
}
