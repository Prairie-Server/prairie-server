package apiv2

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-webauthn/webauthn/protocol"

	"github.com/prairie-server/prairie-server/internal/api/handlers"
	"github.com/prairie-server/prairie-server/internal/auth"
	"github.com/prairie-server/prairie-server/internal/auth/passwordhash"
	"github.com/prairie-server/prairie-server/internal/clientip"
	"github.com/prairie-server/prairie-server/internal/ratelimit"
)

// SecondFactorService is two-step sign-in and passkeys, as the routes use them
// (*handlers.SecondFactorHandler). docs/architecture/second-factors.md has the
// rules behind it.
type SecondFactorService interface {
	CompleteSecondFactor(context.Context, auth.SecondFactorAnswer) (handlers.TokenPairView, error)
	SecondStepPasskeyOptions(ctx context.Context, challenge string) (*protocol.CredentialAssertion, error)
	PasskeysAvailable(context.Context) (string, error)
	BeginPasskeySignIn(context.Context) (*auth.PasskeySignInOptions, error)
	SignInWithPasskey(context.Context, auth.PasskeySignIn) (handlers.TokenPairView, error)

	SecondFactorsOf(ctx context.Context, userID int) (*auth.SecondFactorStatus, error)
	BeginTOTP(context.Context, auth.SecondFactorActor) (*auth.TOTPSetup, error)
	ConfirmTOTP(ctx context.Context, actor auth.SecondFactorActor, code string) ([]string, error)
	RegenerateRecoveryCodes(context.Context, auth.SecondFactorActor) ([]string, error)
	RemoveTOTP(context.Context, auth.SecondFactorActor) error
	BeginPasskeyRegistration(context.Context, auth.SecondFactorActor) (*auth.PasskeyRegistration, error)
	FinishPasskeyRegistration(ctx context.Context, actor auth.SecondFactorActor, challenge, name string, response []byte) (*auth.Passkey, error)
	RenamePasskey(ctx context.Context, actor auth.SecondFactorActor, id, name string) error
	RemovePasskey(ctx context.Context, actor auth.SecondFactorActor, id string) error

	ResetSecondFactors(context.Context, auth.SecondFactorReset) error
}

// secondFactorOperations are the operations getSecondFactors' allowed member
// speaks for.
var secondFactorOperations = []string{
	"beginTwoStepSetup", "confirmTwoStepSetup", "removeTwoStep", "replaceRecoveryCodes",
	"createPasskeyRegistrationOptions", "createPasskey", "renamePasskey", "removePasskey",
}

// secondFactorCacheControl keeps one-time secrets out of every cache.
const secondFactorCacheControl = "no-store"

// SecondFactorChallenge is the second_factor member of a
// second_factor_required problem.
type SecondFactorChallenge struct {
	Challenge string   `json:"challenge" doc:"Secret that names this sign-in. Send it back with the second step. It works once, and only from the password that was just accepted." example:"b1Jx0p3mYk2v"`
	ExpiresAt Instant  `json:"expires_at" doc:"When the challenge ends. After that, sign in with the password again."`
	Methods   []string `json:"methods" doc:"What completes the sign-in: totp (a code from an authenticator app), recovery_code or passkey. Open vocabulary: ignore a method you don't know." example:"[\"totp\",\"recovery_code\"]"`
}

func secondFactorRequiredProblem(required *auth.SecondFactorRequiredError) *Problem {
	methods := make([]string, 0, len(required.Methods))
	for _, method := range required.Methods {
		methods = append(methods, string(method))
	}
	return NewProblem(TypeSecondFactorRequired, "This account uses two-step sign-in. Finish signing in with the second step.").
		WithSecondFactor(SecondFactorChallenge{Challenge: required.Challenge, ExpiresAt: NewInstant(required.ExpiresAt), Methods: methods})
}

// CompleteSecondFactorInput carries one answer to a second-step challenge.
type CompleteSecondFactorInput struct {
	RawBody []byte
	Body    struct {
		Challenge    string          `json:"challenge" minLength:"1" maxLength:"256" doc:"The challenge from the second_factor_required problem." example:"b1Jx0p3mYk2v"`
		TOTPCode     string          `json:"totp_code,omitempty" maxLength:"16" doc:"Six-digit code from the authenticator app. Spaces are ignored." example:"492039"`
		RecoveryCode string          `json:"recovery_code,omitempty" maxLength:"64" doc:"One unused recovery code. Case, spaces and dashes are ignored. It is spent when it works." example:"k7qf-9m2x-4tzc-p8wd"`
		Passkey      json.RawMessage `json:"passkey,omitempty" doc:"The browser's answer to createSecondStepPasskeyOptions, as PublicKeyCredential.toJSON() gives it."`
	}
}

// SecondStepPasskeyOptionsInput names the challenge to answer with a passkey.
type SecondStepPasskeyOptionsInput struct {
	RawBody []byte
	Body    struct {
		Challenge string `json:"challenge" minLength:"1" maxLength:"256" doc:"The challenge from the second_factor_required problem." example:"b1Jx0p3mYk2v"`
	}
}

// PasskeyRequestOptions is what a client hands its platform's passkey API.
type PasskeyRequestOptions struct {
	Options json.RawMessage `json:"options" doc:"WebAuthn request options in their JSON form, for PublicKeyCredential.parseRequestOptionsFromJSON()."`
}

// PasskeyRequestOptionsOutput answers createSecondStepPasskeyOptions.
type PasskeyRequestOptionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         PasskeyRequestOptions
}

// PasskeySignInOptions starts a sign-in with a passkey alone.
type PasskeySignInOptions struct {
	Challenge string          `json:"challenge" doc:"Secret that names this sign-in. Send it back to signInWithPasskey. It works once." example:"b1Jx0p3mYk2v"`
	ExpiresAt Instant         `json:"expires_at" doc:"When the challenge ends."`
	Options   json.RawMessage `json:"options" doc:"WebAuthn request options in their JSON form, for PublicKeyCredential.parseRequestOptionsFromJSON()."`
}

// PasskeySignInOptionsOutput answers createPasskeySignInOptions.
type PasskeySignInOptionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         PasskeySignInOptions
}

// SignInWithPasskeyInput carries the answer to createPasskeySignInOptions.
type SignInWithPasskeyInput struct {
	RawBody []byte
	Body    struct {
		Challenge string          `json:"challenge" minLength:"1" maxLength:"256" doc:"The challenge from createPasskeySignInOptions." example:"b1Jx0p3mYk2v"`
		Passkey   json.RawMessage `json:"passkey" doc:"The browser's answer, as PublicKeyCredential.toJSON() gives it."`
	}
}

// PasskeyCapability says whether this server takes passkeys.
type PasskeyCapability struct {
	Capability
	RelyingPartyID string `json:"relying_party_id,omitempty" doc:"The host name passkeys belong to. A client on another host can't use them. Absent unless the state is available." example:"prairie.example.com"`
}

// PasskeyCapabilityOutput answers getPasskeyCapability.
type PasskeyCapabilityOutput struct {
	Status       int
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         PasskeyCapability
}

// Passkey is one passkey of an account.
type Passkey struct {
	ID         ID       `json:"id" doc:"Passkey identifier." example:"6f1c1f0e-54ab-4f0a-9a55-0d5c1f2b7a10"`
	Name       string   `json:"name" doc:"Name the household gave it." example:"Kitchen laptop"`
	CreatedAt  Instant  `json:"created_at" doc:"When it was added."`
	LastUsedAt *Instant `json:"last_used_at" nullable:"true" doc:"When it last signed in; null if it never has."`
	Usable     bool     `json:"usable" doc:"False if it was made for another host name than the server has now. It can't sign in until the server is back on that name."`
}

func passkeyFrom(p auth.Passkey) Passkey {
	out := Passkey{ID: ID(p.ID), Name: p.Name, CreatedAt: NewInstant(p.CreatedAt), Usable: p.Usable}
	if p.LastUsedAt != nil {
		out.LastUsedAt = new(NewInstant(*p.LastUsedAt))
	}
	return out
}

// SecondFactors is the caller's own two-step sign-in and passkeys.
type SecondFactors struct {
	Capability
	Allowed           bool      `json:"allowed" doc:"Whether this session and profile may change any of it. False hides the controls; the operations check again."`
	TOTPAvailable     bool      `json:"totp_available" doc:"Whether the server can set up an authenticator app."`
	PasskeysAvailable bool      `json:"passkeys_available" doc:"Whether a passkey can be added. It needs a public https address with a host name."`
	RelyingPartyID    string    `json:"relying_party_id,omitempty" doc:"The host name new passkeys belong to. Absent when passkeys are unavailable." example:"prairie.example.com"`
	TwoStepOn         bool      `json:"two_step_on" doc:"Whether a password sign-in needs a second step."`
	TwoStepSince      *Instant  `json:"two_step_since" nullable:"true" doc:"When two-step sign-in was turned on; null while it is off."`
	RecoveryCodesLeft int       `json:"recovery_codes_left" doc:"Unused recovery codes." example:"10"`
	Passkeys          []Passkey `json:"passkeys" doc:"The account's passkeys, oldest first."`
}

// SecondFactorsOutput answers getSecondFactors.
type SecondFactorsOutput struct {
	Status       int
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         SecondFactors
}

// CurrentPasswordInput is a change that only needs the current password.
type CurrentPasswordInput struct {
	RawBody []byte
	Body    struct {
		CurrentPassword string `json:"current_password" minLength:"1" maxLength:"1024" doc:"The account's current password." example:"correct horse battery staple"`
	}
}

// TwoStepSetup is what an authenticator app needs.
type TwoStepSetup struct {
	Secret string `json:"secret" doc:"The key to type into an authenticator app that can't scan, in base32." example:"JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"`
	URI    string `json:"uri" format:"uri" doc:"The otpauth:// address to show as a QR code." example:"otpauth://totp/Prairie:alex?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Prairie"`
}

// TwoStepSetupOutput answers beginTwoStepSetup.
type TwoStepSetupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         TwoStepSetup
}

// ConfirmTwoStepSetupInput proves the app holds the key.
type ConfirmTwoStepSetupInput struct {
	RawBody []byte
	Body    struct {
		Code string `json:"code" minLength:"1" maxLength:"16" doc:"Six-digit code from the authenticator app. Spaces are ignored." example:"492039"`
	}
}

// RecoveryCodes is a fresh set of recovery codes.
type RecoveryCodes struct {
	Codes []string `json:"codes" doc:"The new recovery codes. The server keeps only their hashes, so this is the one time they can be shown." example:"[\"k7qf-9m2x-4tzc-p8wd\"]"`
}

// RecoveryCodesOutput answers the two operations that issue recovery codes.
type RecoveryCodesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         RecoveryCodes
}

// PasskeyRegistrationOptions starts adding a passkey.
type PasskeyRegistrationOptions struct {
	Challenge string          `json:"challenge" doc:"Secret that names this registration. Send it back to createPasskey. It works once." example:"b1Jx0p3mYk2v"`
	ExpiresAt Instant         `json:"expires_at" doc:"When the challenge ends."`
	Options   json.RawMessage `json:"options" doc:"WebAuthn creation options in their JSON form, for PublicKeyCredential.parseCreationOptionsFromJSON()."`
}

// PasskeyRegistrationOptionsOutput answers createPasskeyRegistrationOptions.
type PasskeyRegistrationOptionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         PasskeyRegistrationOptions
}

// CreatePasskeyInput carries the new passkey.
type CreatePasskeyInput struct {
	RawBody []byte
	Body    struct {
		Challenge string          `json:"challenge" minLength:"1" maxLength:"256" doc:"The challenge from createPasskeyRegistrationOptions." example:"b1Jx0p3mYk2v"`
		Name      string          `json:"name" minLength:"1" maxLength:"64" doc:"Name to list it under." example:"Kitchen laptop"`
		Passkey   json.RawMessage `json:"passkey" doc:"The browser's answer, as PublicKeyCredential.toJSON() gives it."`
	}
}

// PasskeyOutput answers createPasskey.
type PasskeyOutput struct {
	Body Passkey
}

// RenamePasskeyInput gives a passkey another name.
type RenamePasskeyInput struct {
	ID      string `path:"passkey_id" format:"uuid" doc:"Passkey identifier." example:"6f1c1f0e-54ab-4f0a-9a55-0d5c1f2b7a10"`
	RawBody []byte
	Body    struct {
		Name string `json:"name" minLength:"1" maxLength:"64" doc:"The new name." example:"Kitchen laptop"`
	}
}

// RemovePasskeyInput removes a passkey.
type RemovePasskeyInput struct {
	ID      string `path:"passkey_id" format:"uuid" doc:"Passkey identifier." example:"6f1c1f0e-54ab-4f0a-9a55-0d5c1f2b7a10"`
	RawBody []byte
	Body    struct {
		CurrentPassword string `json:"current_password" minLength:"1" maxLength:"1024" doc:"The account's current password." example:"correct horse battery staple"`
	}
}

// AdminSecondFactorsInput names the account.
type AdminSecondFactorsInput struct {
	UserID ID `path:"user_id" doc:"Account identifier." example:"42"`
}

// AdminSecondFactors is what an administrator sees of an account's factors.
type AdminSecondFactors struct {
	TwoStepOn    bool `json:"two_step_on" doc:"Whether a password sign-in to the account needs a second step."`
	PasskeyCount int  `json:"passkey_count" doc:"How many passkeys the account has." example:"2"`
}

// AdminSecondFactorsOutput answers getAdminAccountSecondFactors.
type AdminSecondFactorsOutput struct {
	Body AdminSecondFactors
}

func registerSecondFactors(reg *Registry) {
	registerSecondFactorSignIn(reg)
	registerAccountSecondFactors(reg)

	read := adminAccountOperation(http.MethodGet, "/{user_id}/second-factors", "getAdminAccountSecondFactors", false)
	read.Summary = "Read whether an account uses two-step sign-in or passkeys"
	read.Errors = []int{404}
	Register(reg, read, reg.getAdminAccountSecondFactors)

	reset := adminAccountOperation(http.MethodDelete, "/{user_id}/second-factors", "resetAdminAccountSecondFactors", false)
	reset.Summary = "Remove an account's second factors"
	reset.Description = "For someone who lost their authenticator app and recovery codes. Turns two-step sign-in off and removes every passkey and recovery code. The password stays, and the account is signed out everywhere. Only the server owner may reset an administrator, including one resetting their own account. Nothing to remove is still 204."
	reset.DefaultStatus = http.StatusNoContent
	reset.Errors = []int{404}
	Register(reg, reset, reg.resetAdminAccountSecondFactors)
}

func registerSecondFactorSignIn(reg *Registry) {
	public := func(path, id, summary, description string, statuses ...int) Operation {
		op := humaOp(http.MethodPost, Prefix+path, id, "auth", summary)
		op.Description = description
		op.Errors = statuses
		return Operation{Operation: op, RetrySafety: RetrySafetyNonRetryable, Class: ClassPublic, ServiceBacked: true,
			RateLimitBucket: loginDomain, MaxBodyBytes: 64 << 10}
	}
	complete := public("/auth/login/second-factor", "completeSecondFactor", "Finish a two-step sign-in",
		"Answers the challenge of a second_factor_required problem and opens the session. Send exactly one of totp_code, recovery_code and passkey. A wrong answer is 422 and the challenge can be tried again; after five it ends. 401 challenge_invalid means the challenge has ended or was used: sign in with the password again. 429 means too many wrong authenticator codes for the account; a recovery code or passkey still works.", 401, 403, 409, 429)
	Register(reg, complete, reg.completeSecondFactor)
	Register(reg, public("/auth/login/second-factor/passkey-options", "createSecondStepPasskeyOptions", "Get passkey options for a two-step sign-in",
		"Lists the account's passkeys for the browser to choose from. Answer with completeSecondFactor. Asking again replaces the options.", 401, 409), reg.createSecondStepPasskeyOptions)
	Register(reg, public("/auth/passkeys/options", "createPasskeySignInOptions", "Start a sign-in with a passkey",
		"Needs no user name: the browser offers the passkeys it has for this server. Answer with signInWithPasskey.", 409), reg.createPasskeySignInOptions)
	signIn := public("/auth/passkeys/sign-in", "signInWithPasskey", "Sign in with a passkey",
		"Opens a session with a passkey alone. The passkey checks the person itself, so there is no second step. 401 challenge_invalid means the challenge has ended or was used.", 401, 403, 409, 429)
	Register(reg, signIn, reg.signInWithPasskey)
	declareRetryAfter(reg, "Seconds to wait before trying again.", complete, signIn)

	Register(reg, Operation{Operation: humaOp(http.MethodGet, Prefix+"/auth/passkeys/capability", "getPasskeyCapability", "auth",
		"Discover whether this server takes passkeys"), Class: ClassPublic}, reg.getPasskeyCapability)
}

func registerAccountSecondFactors(reg *Registry) {
	Register(reg, Operation{Operation: humaOp(http.MethodGet, Prefix+"/account/second-factors", "getSecondFactors", "account",
		"Read the account's two-step sign-in and passkeys"), Class: ClassProfileScoped, ProfileOptional: true, ServiceBacked: true,
		Origins: grantedCapability}, reg.getSecondFactors)

	change := func(method, path, id, summary, description string, status int, audited bool, statuses ...int) Operation {
		op := humaOp(method, Prefix+"/account/"+path, id, "account", summary)
		op.Description = description + mainProfileRule
		op.DefaultStatus = status
		op.Errors = append([]int{403, 409}, statuses...)
		return withOrigins(mainProfileOnly(Operation{Operation: op, RetrySafety: RetrySafetyNonRetryable, ServiceBacked: true,
			RateLimitBucket: bucketPasswordChange, MaxBodyBytes: 64 << 10, Audited: audited, DemoRestricted: true}), grantedRefusedSignIn)
	}
	Register(reg, change(http.MethodPost, "second-factors/totp", "beginTwoStepSetup", "Start setting up an authenticator app",
		"Returns a new key. Nothing changes until confirmTwoStepSetup proves the app has it. Starting again replaces an unconfirmed key.", 200, false), reg.beginTwoStepSetup)
	confirm := change(http.MethodPost, "second-factors/totp/confirm", "confirmTwoStepSetup", "Turn two-step sign-in on",
		"Takes a code from the app and returns the recovery codes, once. From now on a password sign-in needs a second step, and apps that can only send a password are refused. Other sessions stay signed in. 429 means too many wrong codes.", 200, true, 429)
	Register(reg, confirm, reg.confirmTwoStepSetup)
	declareRetryAfter(reg, "Seconds to wait before trying again.", confirm)
	Register(reg, change(http.MethodPost, "second-factors/totp/remove", "removeTwoStep", "Turn two-step sign-in off",
		"Forgets the authenticator app and the recovery codes. Passkeys stay. Already off is still 204.", 204, true), reg.removeTwoStep)
	Register(reg, change(http.MethodPost, "second-factors/recovery-codes", "replaceRecoveryCodes", "Replace the recovery codes",
		"Returns a new set, once. The old codes stop working.", 200, true), reg.replaceRecoveryCodes)
	Register(reg, change(http.MethodPost, "passkeys/options", "createPasskeyRegistrationOptions", "Start adding a passkey",
		"Answer with createPasskey.", 200, false), reg.createPasskeyRegistrationOptions)
	Register(reg, change(http.MethodPost, "passkeys", "createPasskey", "Add a passkey",
		"The passkey signs in by itself from now on. Adding one doesn't turn two-step sign-in on. 409 if the challenge has ended or the account has the most passkeys it can.", 201, true), reg.createPasskey)
	Register(reg, change(http.MethodPut, "passkeys/{passkey_id}/name", "renamePasskey", "Rename a passkey", "Changes only the name.", 204, false, 404), reg.renamePasskey)
	Register(reg, change(http.MethodPost, "passkeys/{passkey_id}/remove", "removePasskey", "Remove a passkey",
		"It can't sign in from now on. Sessions it opened stay.", 204, true, 404), reg.removePasskey)
}

// Sign-in.

func (reg *Registry) completeSecondFactor(ctx context.Context, in *CompleteSecondFactorInput) (*LoginOutput, error) {
	if p := rejectNonNullableNulls(in.RawBody, nil); p != nil {
		return nil, p
	}
	answers := 0
	for _, given := range []bool{in.Body.TOTPCode != "", in.Body.RecoveryCode != "", len(in.Body.Passkey) > 0} {
		if given {
			answers++
		}
	}
	if answers != 1 {
		return nil, invalidMember("", "Send exactly one of totp_code, recovery_code and passkey.")
	}
	if reg.deps.SecondFactors == nil {
		return nil, unavailable(loginDomain)
	}
	answer := auth.SecondFactorAnswer{Challenge: in.Body.Challenge, TOTPCode: in.Body.TOTPCode, RecoveryCode: in.Body.RecoveryCode,
		Passkey: in.Body.Passkey, DeviceName: signInDeviceName(ctx), IP: clientip.FromContext(ctx)}
	view, err := reg.deps.SecondFactors.CompleteSecondFactor(withClientDevice(ctx), answer)
	if errors.Is(err, auth.ErrSecondFactorCodeInvalid) {
		if answer.RecoveryCode != "" {
			return nil, invalidMember("recovery_code", "Recovery code is wrong or already used.")
		}
		return nil, invalidMember("totp_code", "Code is wrong or already used.")
	}
	if err != nil {
		return nil, secondStepProblem(err)
	}
	return &LoginOutput{Body: tokenPairFromView(view)}, nil
}

func (reg *Registry) createSecondStepPasskeyOptions(ctx context.Context, in *SecondStepPasskeyOptionsInput) (*PasskeyRequestOptionsOutput, error) {
	if p := rejectNonNullableNulls(in.RawBody, nil); p != nil {
		return nil, p
	}
	if reg.deps.SecondFactors == nil {
		return nil, unavailable(loginDomain)
	}
	assertion, err := reg.deps.SecondFactors.SecondStepPasskeyOptions(ctx, in.Body.Challenge)
	if err != nil {
		return nil, secondStepProblem(err)
	}
	options, err := json.Marshal(assertion.Response)
	if err != nil {
		return nil, serviceProblem(err)
	}
	return &PasskeyRequestOptionsOutput{CacheControl: secondFactorCacheControl, Body: PasskeyRequestOptions{Options: options}}, nil
}

func (reg *Registry) createPasskeySignInOptions(ctx context.Context, _ *struct{}) (*PasskeySignInOptionsOutput, error) {
	if reg.deps.SecondFactors == nil {
		return nil, unavailable(loginDomain)
	}
	begun, err := reg.deps.SecondFactors.BeginPasskeySignIn(ctx)
	if err != nil {
		return nil, secondStepProblem(err)
	}
	options, err := json.Marshal(begun.Options.Response)
	if err != nil {
		return nil, serviceProblem(err)
	}
	return &PasskeySignInOptionsOutput{CacheControl: secondFactorCacheControl, Body: PasskeySignInOptions{
		Challenge: begun.Challenge, ExpiresAt: NewInstant(begun.ExpiresAt), Options: options}}, nil
}

func (reg *Registry) signInWithPasskey(ctx context.Context, in *SignInWithPasskeyInput) (*LoginOutput, error) {
	if p := rejectNonNullableNulls(in.RawBody, nil); p != nil {
		return nil, p
	}
	if reg.deps.SecondFactors == nil {
		return nil, unavailable(loginDomain)
	}
	view, err := reg.deps.SecondFactors.SignInWithPasskey(withClientDevice(ctx), auth.PasskeySignIn{
		Challenge: in.Body.Challenge, Response: in.Body.Passkey, DeviceName: signInDeviceName(ctx), IP: clientip.FromContext(ctx)})
	if err != nil {
		return nil, secondStepProblem(err)
	}
	return &LoginOutput{Body: tokenPairFromView(view)}, nil
}

func (reg *Registry) getPasskeyCapability(ctx context.Context, _ *CapabilityInput) (*PasskeyCapabilityOutput, error) {
	body := PasskeyCapability{Capability: Capability{State: StateNotConfigured}}
	if reg.deps.SecondFactors != nil {
		rpID, err := reg.deps.SecondFactors.PasskeysAvailable(ctx)
		if err != nil {
			return nil, serviceProblem(err)
		}
		if rpID != "" {
			body.State, body.RelyingPartyID = StateAvailable, rpID
		}
	}
	return &PasskeyCapabilityOutput{CacheControl: cachePrivateNoCache, Body: body}, nil
}

func signInDeviceName(ctx context.Context) string {
	if r := requestFrom(ctx); r != nil {
		return r.UserAgent()
	}
	return ""
}

// secondStepProblem maps what a sign-in with a factor can fail with. The
// refusals a password sign-in shares are loginProblem's.
func secondStepProblem(err error) *Problem {
	switch {
	case errors.Is(err, auth.ErrSecondFactorChallengeInvalid):
		return NewProblem(TypeChallengeInvalid, "This sign-in has ended. Start again.")
	case errors.Is(err, auth.ErrPasskeyInvalid):
		return invalidMember("passkey", "This passkey couldn't be used to sign in.")
	}
	if p := factorsUnavailableProblem(err); p != nil {
		return p
	}
	return loginProblem(err)
}

func factorsUnavailableProblem(err error) *Problem {
	switch {
	case errors.Is(err, auth.ErrPasskeysUnavailable):
		return NewProblem(TypeCapabilityNotConfigured, "Passkeys need this server to have a public https address with a host name.")
	case errors.Is(err, auth.ErrSecondFactorsUnavailable):
		return NewProblem(TypeCapabilityNotConfigured, "Two-step sign-in isn't available on this server.")
	}
	return nil
}

// invalidMember refuses one member of the body, or the body itself.
func invalidMember(member, detail string) *Problem {
	location := locationBody
	if member != "" {
		location += "." + member
	}
	return NewProblem(TypeValidationFailed, validationSummary).WithErrors(ProblemError{Location: location, Code: codeInvalid, Detail: detail})
}

// The caller's own account.

func (reg *Registry) getSecondFactors(ctx context.Context, _ *CapabilityInput) (*SecondFactorsOutput, error) {
	out := &SecondFactorsOutput{CacheControl: cachePrivateNoCache, Body: SecondFactors{
		Capability: Capability{State: StateNotConfigured}, Passkeys: []Passkey{}}}
	if reg.deps.SecondFactors == nil {
		return out, nil
	}
	claims := claimsFrom(ctx)
	if claims == nil {
		return nil, NewProblem(TypeAuthenticationRequired, "Authentication is required.")
	}
	status, err := reg.deps.SecondFactors.SecondFactorsOf(ctx, claims.UserID)
	if err != nil {
		return nil, serviceProblem(err)
	}
	allowed, p := reg.secondFactorsAllowed(ctx, claims, status)
	if p != nil {
		return nil, p
	}
	body := &out.Body
	body.State = StateAvailable
	body.Allowed = allowed
	body.TOTPAvailable = status.TOTPAvailable
	body.PasskeysAvailable = status.RelyingPartyID != ""
	body.RelyingPartyID = status.RelyingPartyID
	body.TwoStepOn = status.TwoStepOn
	if status.TwoStepSince != nil {
		body.TwoStepSince = new(NewInstant(*status.TwoStepSince))
	}
	body.RecoveryCodesLeft = status.RecoveryCodesLeft
	for _, passkey := range status.Passkeys {
		body.Passkeys = append(body.Passkeys, passkeyFrom(passkey))
	}
	return out, nil
}

// secondFactorsAllowed answers for the gates secondFactorActor applies, so a
// client never offers a change this caller would be refused.
func (reg *Registry) secondFactorsAllowed(ctx context.Context, claims *auth.Claims, status *auth.SecondFactorStatus) (bool, *Problem) {
	if !status.Allowed || !claims.IsOwnLoginSession() || claims.PasswordChangeRequired || !demoAllows(ctx, reg.deps.DemoSettings) ||
		reg.deps.AppKeys == nil || !reg.memberPermitted(ctx, "getSecondFactors allowed") {
		return false, nil
	}
	if ok, p := reg.sessionMayIssueCredential(ctx, claims); !ok || p != nil {
		return false, p
	}
	_, err := verifiedMainProfile(ctx, reg.deps.AppKeys)
	if err == nil {
		return true, nil
	}
	p, _ := errors.AsType[*Problem](err)
	if p == nil {
		return false, serviceProblem(err)
	}
	if p.Type == TypeMainProfileRequired.URI() || p.Type == TypeProfileVerificationRequired.URI() {
		return false, nil
	}
	return false, p
}

// secondFactorActor is who changes the account's factors, once the request may.
func (reg *Registry) secondFactorActor(ctx context.Context, raw []byte, password string) (auth.SecondFactorActor, error) {
	var none auth.SecondFactorActor
	if p := rejectNonNullableNulls(raw, nil); p != nil {
		return none, p
	}
	if reg.deps.SecondFactors == nil || reg.deps.AppKeys == nil {
		return none, unavailable("account")
	}
	claims := claimsFrom(ctx)
	if claims == nil {
		return none, NewProblem(TypeAuthenticationRequired, "Authentication is required.")
	}
	if !claims.IsOwnLoginSession() {
		return none, appKeyProblem(auth.NotOwnSessionError(claims))
	}
	if p := reg.credentialSessionProblem(ctx, claims); p != nil {
		return none, p
	}
	acting, err := verifiedMainProfile(ctx, reg.deps.AppKeys)
	if err != nil {
		return none, err
	}
	return auth.SecondFactorActor{Claims: claims, Acting: acting, Password: password}, nil
}

func secondFactorChangeProblem(err error) error {
	if p := factorsUnavailableProblem(err); p != nil {
		return p
	}
	if locked, ok := errors.AsType[*auth.SecondFactorLockedError](err); ok {
		return NewProblem(TypeRateLimited, "Too many wrong authenticator codes. Try again later.").
			WithRetryAfter(ratelimit.RetryAfterSeconds(locked.RetryAfter))
	}
	switch {
	case errors.Is(err, auth.ErrCurrentPasswordInvalid):
		return invalidMember("current_password", "Current password is incorrect.")
	case errors.Is(err, auth.ErrSecondFactorCodeInvalid):
		return invalidMember("code", "Code is wrong or has expired.")
	case errors.Is(err, auth.ErrPasskeyInvalid):
		return invalidMember("passkey", "This passkey couldn't be added.")
	case errors.Is(err, auth.ErrPasskeyName):
		return invalidMember("name", "Name must have 1 to 64 characters.")
	case errors.Is(err, auth.ErrPasskeyNotFound):
		return NewProblem(TypeNotFound, "Passkey not found.")
	case errors.Is(err, auth.ErrPasskeyLimit):
		return NewProblem(TypeConflict, "This account has the most passkeys it can. Remove one first.")
	case errors.Is(err, auth.ErrTwoStepAlreadyOn):
		return NewProblem(TypeConflict, "Two-step sign-in is already on.")
	case errors.Is(err, auth.ErrTwoStepNotOn):
		return NewProblem(TypeConflict, "Two-step sign-in is off.")
	case errors.Is(err, auth.ErrTwoStepSetupNotStarted):
		return NewProblem(TypeConflict, "Start setting up the authenticator app again.")
	case errors.Is(err, auth.ErrSecondFactorChallengeInvalid):
		return NewProblem(TypeConflict, "Adding this passkey took too long. Start again.")
	case errors.Is(err, passwordhash.ErrBusy):
		return passwordHashBusyProblem()
	case errors.Is(err, auth.ErrLocalLoginDisabled), errors.Is(err, auth.ErrPasswordLoginDisabled):
		return NewProblem(TypeLocalLoginDisabled, "Password sign-in is off for this account.")
	case errors.Is(err, auth.ErrNotPermitted):
		return NewProblem(TypeNotPermitted, "This account can't change how it signs in.")
	case errors.Is(err, auth.ErrSessionIdentityGone):
		return NewProblem(TypePermissionDenied, "This session can't change how the account signs in.")
	}
	return appKeyProblem(err)
}

func (reg *Registry) beginTwoStepSetup(ctx context.Context, in *CurrentPasswordInput) (*TwoStepSetupOutput, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, in.Body.CurrentPassword)
	if err != nil {
		return nil, err
	}
	setup, err := reg.deps.SecondFactors.BeginTOTP(ctx, actor)
	if err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return &TwoStepSetupOutput{CacheControl: secondFactorCacheControl, Body: TwoStepSetup{Secret: setup.Secret, URI: setup.URI}}, nil
}

func (reg *Registry) confirmTwoStepSetup(ctx context.Context, in *ConfirmTwoStepSetupInput) (*RecoveryCodesOutput, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, "")
	if err != nil {
		return nil, err
	}
	codes, err := reg.deps.SecondFactors.ConfirmTOTP(ctx, actor, in.Body.Code)
	if err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return &RecoveryCodesOutput{CacheControl: secondFactorCacheControl, Body: RecoveryCodes{Codes: codes}}, nil
}

func (reg *Registry) removeTwoStep(ctx context.Context, in *CurrentPasswordInput) (*struct{}, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, in.Body.CurrentPassword)
	if err != nil {
		return nil, err
	}
	if err := reg.deps.SecondFactors.RemoveTOTP(ctx, actor); err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return nil, nil
}

func (reg *Registry) replaceRecoveryCodes(ctx context.Context, in *CurrentPasswordInput) (*RecoveryCodesOutput, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, in.Body.CurrentPassword)
	if err != nil {
		return nil, err
	}
	codes, err := reg.deps.SecondFactors.RegenerateRecoveryCodes(ctx, actor)
	if err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return &RecoveryCodesOutput{CacheControl: secondFactorCacheControl, Body: RecoveryCodes{Codes: codes}}, nil
}

func (reg *Registry) createPasskeyRegistrationOptions(ctx context.Context, in *CurrentPasswordInput) (*PasskeyRegistrationOptionsOutput, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, in.Body.CurrentPassword)
	if err != nil {
		return nil, err
	}
	begun, err := reg.deps.SecondFactors.BeginPasskeyRegistration(ctx, actor)
	if err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	options, err := json.Marshal(begun.Options.Response)
	if err != nil {
		return nil, serviceProblem(err)
	}
	return &PasskeyRegistrationOptionsOutput{CacheControl: secondFactorCacheControl, Body: PasskeyRegistrationOptions{
		Challenge: begun.Challenge, ExpiresAt: NewInstant(begun.ExpiresAt), Options: options}}, nil
}

func (reg *Registry) createPasskey(ctx context.Context, in *CreatePasskeyInput) (*PasskeyOutput, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, "")
	if err != nil {
		return nil, err
	}
	passkey, err := reg.deps.SecondFactors.FinishPasskeyRegistration(ctx, actor, in.Body.Challenge, in.Body.Name, in.Body.Passkey)
	if err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return &PasskeyOutput{Body: passkeyFrom(*passkey)}, nil
}

func (reg *Registry) renamePasskey(ctx context.Context, in *RenamePasskeyInput) (*struct{}, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, "")
	if err != nil {
		return nil, err
	}
	if err := reg.deps.SecondFactors.RenamePasskey(ctx, actor, in.ID, in.Body.Name); err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return nil, nil
}

func (reg *Registry) removePasskey(ctx context.Context, in *RemovePasskeyInput) (*struct{}, error) {
	actor, err := reg.secondFactorActor(ctx, in.RawBody, in.Body.CurrentPassword)
	if err != nil {
		return nil, err
	}
	if err := reg.deps.SecondFactors.RemovePasskey(ctx, actor, in.ID); err != nil {
		return nil, secondFactorChangeProblem(err)
	}
	return nil, nil
}

// Another account, by an administrator.

func (reg *Registry) getAdminAccountSecondFactors(ctx context.Context, in *AdminSecondFactorsInput) (*AdminSecondFactorsOutput, error) {
	id, p := adminAccountID(in.UserID)
	if p != nil {
		return nil, p
	}
	if reg.deps.SecondFactors == nil {
		return nil, unavailable("account")
	}
	status, err := reg.deps.SecondFactors.SecondFactorsOf(ctx, id)
	if err != nil {
		return nil, adminSecondFactorProblem(err)
	}
	return &AdminSecondFactorsOutput{Body: AdminSecondFactors{TwoStepOn: status.TwoStepOn, PasskeyCount: len(status.Passkeys)}}, nil
}

func (reg *Registry) resetAdminAccountSecondFactors(ctx context.Context, in *AdminSecondFactorsInput) (*struct{}, error) {
	id, p := adminAccountID(in.UserID)
	if p != nil {
		return nil, p
	}
	claims := claimsFrom(ctx)
	if claims == nil {
		return nil, NewProblem(TypeAuthenticationRequired, "Authentication is required.")
	}
	if reg.deps.SecondFactors == nil {
		return nil, unavailable("account")
	}
	if err := reg.deps.SecondFactors.ResetSecondFactors(ctx, auth.SecondFactorReset{UserID: id, IssuedBy: claims.UserID}); err != nil {
		return nil, adminSecondFactorProblem(err)
	}
	return nil, nil
}

func adminSecondFactorProblem(err error) *Problem {
	if errors.Is(err, auth.ErrNotFound) {
		return NewProblem(TypeNotFound, "Account not found.")
	}
	return serviceProblem(err)
}
