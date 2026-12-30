package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/google/uuid"

	"github.com/prairie-server/prairie-server/internal/auditmutation"
	"github.com/prairie-server/prairie-server/internal/auditmutation/audittest"
	"github.com/prairie-server/prairie-server/internal/config"
	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/secret"
)

const (
	testPublicURL = "https://prairie.example.test"
	// externalSignInPassword is the one behind externalSignInPasswordHash.
	externalSignInPassword = "correct horse battery"
)

// factorEnv is a keyEnv whose server can hold second factors and passkeys.
type factorEnv struct{ *keyEnv }

func newFactorEnv(t *testing.T, label string) *factorEnv {
	t.Helper()
	env := &factorEnv{newKeyEnv(t, label)}
	cipher, err := secret.New([]byte("second-factor-test-secret-0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	env.svc.SetSecretCipher(cipher)
	t.Cleanup(saveSettings(t, env.pool, config.ServerPublicURLSettingKey))
	env.publicURL(t, testPublicURL)
	return env
}

func (e *factorEnv) publicURL(t *testing.T, value string) {
	t.Helper()
	e.exec(t, `INSERT INTO server_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, config.ServerPublicURLSettingKey, value)
}

func (e *factorEnv) actor(t *testing.T, user *models.User) SecondFactorActor {
	t.Helper()
	return SecondFactorActor{Claims: e.loginSession(t, user, models.SessionOpenedPassword, nil), Password: externalSignInPassword}
}

// authenticator is the app a person set up.
type authenticator struct {
	secret []byte
	codes  []string
}

// code is one the account has not used: the last used step is forgotten first,
// since the tests use more codes than half a minute allows.
func (e *factorEnv) code(t *testing.T, user *models.User, app *authenticator) string {
	t.Helper()
	e.exec(t, `UPDATE auth_totp_factors SET last_used_step = 0 WHERE user_id = $1`, user.ID)
	return totpCode(app.secret, totpStep(time.Now()))
}

func (e *factorEnv) twoStep(t *testing.T, user *models.User) *authenticator {
	t.Helper()
	actor := e.actor(t, user)
	setup, err := e.svc.BeginTOTP(t.Context(), actor)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	key, err := unpaddedBase32.DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	app := &authenticator{secret: key}
	ctx := e.addedCtx(t, "/api/v2/account/second-factors/totp/confirm", &user.ID)
	if app.codes, err = e.svc.ConfirmTOTP(ctx, actor, e.code(t, user, app)); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	return app
}

// passwordStep signs in with the right password and returns the challenge.
func (e *factorEnv) passwordStep(t *testing.T, user *models.User) *SecondFactorRequiredError {
	t.Helper()
	pair, _, err := e.svc.Login(t.Context(), user.Username, externalSignInPassword, "test", "")
	var required *SecondFactorRequiredError
	if !errors.As(err, &required) || pair != nil {
		t.Fatalf("password sign-in = %v, %v; want a second step", pair, err)
	}
	return required
}

func (e *factorEnv) complete(t *testing.T, in SecondFactorAnswer) error {
	t.Helper()
	in.DeviceName = "test"
	pair, _, err := e.svc.CompleteSecondFactor(t.Context(), in)
	if (pair != nil) != (err == nil) {
		t.Fatalf("complete = %v, %v", pair, err)
	}
	return err
}

func (e *factorEnv) sessionCount(t *testing.T, user *models.User) (count int) {
	t.Helper()
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM auth_sessions WHERE user_id = $1`, user.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func wantErr(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestTwoStepSignInDB(t *testing.T) {
	env := newFactorEnv(t, "twostep")
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *factorEnv, *models.User, *authenticator)
	}{
		{"a code finishes the sign-in once", codeFinishesOnce},
		{"a recovery code works once", recoveryCodeOnce},
		{"wrong answers end the challenge", wrongAnswersEndChallenge},
		{"many wrong codes pause codes only", wrongCodesPause},
		{"a new password voids the challenge", newPasswordVoids},
		{"an expired challenge", expiredChallenge},
		{"a disabled account", disabledAccount},
		{"turning it off", turnOff},
		{"new recovery codes replace the old", newRecoveryCodesReplace},
		{"an administrator's reset", adminReset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := env.localAccount(t, "twostep-"+uuid.NewString()[:8], models.RoleUser)
			tc.run(t, env, user, env.twoStep(t, user))
		})
	}
}

func codeFinishesOnce(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	audittest.One(t, env.pool, auditmutation.ActionTwoStepEnabled, auditmutation.TargetUser, strconv.Itoa(user.ID))
	before := env.sessionCount(t, user)
	first, second := env.passwordStep(t, user), env.passwordStep(t, user)
	if !slices.Contains(first.Methods, SecondFactorTOTP) || !slices.Contains(first.Methods, SecondFactorRecoveryCode) || slices.Contains(first.Methods, SecondFactorPasskey) {
		t.Fatalf("methods = %v", first.Methods)
	}
	if got := env.sessionCount(t, user); got != before {
		t.Fatalf("the password alone opened %d sessions", got-before)
	}
	code := env.code(t, user, app)
	if err := env.complete(t, SecondFactorAnswer{Challenge: first.Challenge, TOTPCode: code}); err != nil {
		t.Fatalf("the right code: %v", err)
	}
	if got := env.sessionCount(t, user); got != before+1 {
		t.Fatalf("sessions after = %d, want %d", got, before+1)
	}
	wantErr(t, "the same code again", env.complete(t, SecondFactorAnswer{Challenge: second.Challenge, TOTPCode: code}), ErrSecondFactorCodeInvalid)
	wantErr(t, "the spent challenge", env.complete(t, SecondFactorAnswer{Challenge: first.Challenge, TOTPCode: env.code(t, user, app)}), ErrSecondFactorChallengeInvalid)
	wantErr(t, "a made-up challenge", env.complete(t, SecondFactorAnswer{Challenge: "nope", TOTPCode: env.code(t, user, app)}), ErrSecondFactorChallengeInvalid)
	if _, _, err := env.svc.Login(t.Context(), user.Username, "not the password", "test", ""); err == nil || errors.Is(err, ErrSecondFactorRequired) {
		t.Fatalf("a wrong password = %v, must not reveal that a second step is on", err)
	}
}

func recoveryCodeOnce(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	if err := env.complete(t, SecondFactorAnswer{Challenge: env.passwordStep(t, user).Challenge, RecoveryCode: app.codes[0]}); err != nil {
		t.Fatalf("a recovery code: %v", err)
	}
	wantErr(t, "a spent recovery code", env.complete(t, SecondFactorAnswer{Challenge: env.passwordStep(t, user).Challenge, RecoveryCode: app.codes[0]}), ErrSecondFactorCodeInvalid)
	status, err := env.svc.SecondFactorsOf(t.Context(), user.ID)
	if err != nil || !status.TwoStepOn || status.RecoveryCodesLeft != len(app.codes)-1 {
		t.Fatalf("status = %+v, %v", status, err)
	}
}

func wrongAnswersEndChallenge(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	challenge := env.passwordStep(t, user).Challenge
	for range secondFactorWrongAnswerLimit {
		wantErr(t, "a wrong recovery code", env.complete(t, SecondFactorAnswer{Challenge: challenge, RecoveryCode: "AAAA-AAAA-AAAA-AAAA"}), ErrSecondFactorCodeInvalid)
	}
	wantErr(t, "the right code after too many wrong ones", env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: env.code(t, user, app)}), ErrSecondFactorChallengeInvalid)
}

func wrongCodesPause(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	var challenge string
	for i := range totpWrongCodeLimit {
		// A fresh challenge must not give fresh attempts.
		if i%(secondFactorWrongAnswerLimit-1) == 0 {
			challenge = env.passwordStep(t, user).Challenge
		}
		wantErr(t, "a wrong code", env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: "nope"}), ErrSecondFactorCodeInvalid)
	}
	challenge = env.passwordStep(t, user).Challenge
	var locked *SecondFactorLockedError
	// More than the wrong-answer limit: a refusal while paused costs nothing.
	for range secondFactorWrongAnswerLimit + 1 {
		err := env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: env.code(t, user, app)})
		if !errors.As(err, &locked) || locked.RetryAfter <= 0 || locked.RetryAfter > totpLockBase {
			t.Fatalf("the right code while paused = %v", err)
		}
	}
	if err := env.complete(t, SecondFactorAnswer{Challenge: challenge, RecoveryCode: app.codes[0]}); err != nil {
		t.Fatalf("a recovery code while paused: %v", err)
	}
	env.exec(t, `UPDATE auth_totp_factors SET locked_until = clock_timestamp() - interval '1 second' WHERE user_id = $1`, user.ID)
	if err := env.complete(t, SecondFactorAnswer{Challenge: env.passwordStep(t, user).Challenge, TOTPCode: env.code(t, user, app)}); err != nil {
		t.Fatalf("the right code after the pause: %v", err)
	}
}

func newPasswordVoids(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	challenge := env.passwordStep(t, user).Challenge
	env.exec(t, `UPDATE users SET password_hash = password_hash || 'x' WHERE id = $1`, user.ID)
	wantErr(t, "a challenge from the old password", env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: env.code(t, user, app)}), ErrSecondFactorChallengeInvalid)
}

func expiredChallenge(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	challenge := env.passwordStep(t, user).Challenge
	env.exec(t, `UPDATE auth_second_factor_challenges SET created_at = created_at - interval '1 hour', expires_at = expires_at - interval '1 hour' WHERE user_id = $1`, user.ID)
	wantErr(t, "an expired challenge", env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: env.code(t, user, app)}), ErrSecondFactorChallengeInvalid)
}

func disabledAccount(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	challenge := env.passwordStep(t, user).Challenge
	before := env.sessionCount(t, user)
	env.exec(t, `UPDATE users SET enabled = false WHERE id = $1`, user.ID)
	if err := env.complete(t, SecondFactorAnswer{Challenge: challenge, TOTPCode: env.code(t, user, app)}); err == nil {
		t.Fatal("a disabled account signed in")
	}
	if got := env.sessionCount(t, user); got != before {
		t.Fatalf("%d sessions opened", got-before)
	}
}

func turnOff(t *testing.T, env *factorEnv, user *models.User, _ *authenticator) {
	ctx := env.addedCtx(t, "/api/v2/account/second-factors/totp/remove", &user.ID)
	actor := env.actor(t, user)
	wrong := actor
	wrong.Password = "not the password"
	wantErr(t, "turning off with a wrong password", env.svc.RemoveTOTP(ctx, wrong), ErrCurrentPasswordInvalid)
	if _, err := env.svc.BeginTOTP(ctx, actor); !errors.Is(err, ErrTwoStepAlreadyOn) {
		t.Fatalf("setting up again over a live authenticator = %v", err)
	}
	if err := env.svc.RemoveTOTP(ctx, actor); err != nil {
		t.Fatalf("turning off: %v", err)
	}
	audittest.One(t, env.pool, auditmutation.ActionTwoStepDisabled, auditmutation.TargetUser, strconv.Itoa(user.ID))
	if _, _, err := env.svc.Login(ctx, user.Username, externalSignInPassword, "test", ""); err != nil {
		t.Fatalf("password sign-in with two-step off: %v", err)
	}
	if err := env.svc.RemoveTOTP(ctx, env.actor(t, user)); err != nil {
		t.Fatalf("turning off twice: %v", err)
	}
	audittest.One(t, env.pool, auditmutation.ActionTwoStepDisabled, auditmutation.TargetUser, strconv.Itoa(user.ID))
}

func newRecoveryCodesReplace(t *testing.T, env *factorEnv, user *models.User, app *authenticator) {
	ctx := env.addedCtx(t, "/api/v2/account/second-factors/recovery-codes", &user.ID)
	fresh, err := env.svc.RegenerateRecoveryCodes(ctx, env.actor(t, user))
	if err != nil {
		t.Fatal(err)
	}
	audittest.One(t, env.pool, auditmutation.ActionRecoveryCodesReplaced, auditmutation.TargetUser, strconv.Itoa(user.ID)).AssertNoSecrets(t, fresh...)
	challenge := env.passwordStep(t, user).Challenge
	wantErr(t, "an old recovery code", env.complete(t, SecondFactorAnswer{Challenge: challenge, RecoveryCode: app.codes[0]}), ErrSecondFactorCodeInvalid)
	if err := env.complete(t, SecondFactorAnswer{Challenge: challenge, RecoveryCode: fresh[0]}); err != nil {
		t.Fatalf("a new recovery code: %v", err)
	}
}

func adminReset(t *testing.T, env *factorEnv, user *models.User, _ *authenticator) {
	env.addPasskey(t, user, newSoftKey(t))
	session := env.loginSession(t, user, models.SessionOpenedPassword, nil)
	admin := env.localAccount(t, "twostep-admin-"+uuid.NewString()[:8], models.RoleAdmin)
	other := env.localAccount(t, "twostep-other-"+uuid.NewString()[:8], models.RoleAdmin)
	ctx := env.addedCtx(t, "/api/v2/admin/users/{user_id}/second-factors", &admin.ID)
	if err := env.svc.ResetSecondFactors(ctx, SecondFactorReset{UserID: other.ID, IssuedBy: admin.ID}); err == nil {
		t.Fatal("an administrator who isn't the owner reset another administrator")
	}
	wantErr(t, "an administrator resetting themself",
		env.svc.ResetSecondFactors(ctx, SecondFactorReset{UserID: admin.ID, IssuedBy: admin.ID}), ErrAdminProtected)
	if err := env.svc.ResetSecondFactors(ctx, SecondFactorReset{UserID: user.ID, IssuedBy: admin.ID}); err != nil {
		t.Fatalf("reset: %v", err)
	}
	audittest.One(t, env.pool, auditmutation.ActionSecondFactorsReset, auditmutation.TargetUser, strconv.Itoa(user.ID))
	if env.sessionLive(t, session.SessionID, user.ID) {
		t.Fatal("the account is still signed in after the reset")
	}
	status, err := env.svc.SecondFactorsOf(ctx, user.ID)
	if err != nil || status.TwoStepOn || len(status.Passkeys) != 0 {
		t.Fatalf("status after the reset = %+v, %v", status, err)
	}
	if _, _, err := env.svc.Login(ctx, user.Username, externalSignInPassword, "test", ""); err != nil {
		t.Fatalf("password sign-in after the reset: %v", err)
	}
}

// Starting setup changes nothing about signing in, and only the account's own
// login session may do it.
func TestTwoStepSetupDB(t *testing.T) {
	env := newFactorEnv(t, "twostepsetup")
	ctx := t.Context()
	user := env.localAccount(t, "twostepsetup-user", models.RoleUser)
	actor := env.actor(t, user)
	if _, err := env.svc.ConfirmTOTP(ctx, actor, "000000"); !errors.Is(err, ErrTwoStepSetupNotStarted) {
		t.Fatalf("confirming before setup = %v", err)
	}
	if _, err := env.svc.BeginTOTP(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.ConfirmTOTP(ctx, actor, "nope"); !errors.Is(err, ErrSecondFactorCodeInvalid) {
		t.Fatalf("confirming with a wrong code = %v", err)
	}
	if _, _, err := env.svc.Login(ctx, user.Username, externalSignInPassword, "test", ""); err != nil {
		t.Fatalf("sign-in while setup is unfinished: %v", err)
	}
	stranger := actor
	stranger.Claims = &Claims{UserID: user.ID, Role: user.Role, TokenType: TokenTypeAccess}
	if _, err := env.svc.BeginTOTP(ctx, stranger); err == nil {
		t.Fatal("setup from a request with no login session")
	}
	env.exec(t, `UPDATE users SET local_password_login_enabled = false WHERE id = $1`, user.ID)
	if _, err := env.svc.BeginTOTP(ctx, actor); err == nil {
		t.Fatal("setup on an account that doesn't sign in with a password here")
	}
}

// softKey is a passkey authenticator in memory.
type softKey struct {
	id     []byte
	key    *ecdsa.PrivateKey
	handle []byte
	count  uint32
	// origin and unverified let a test answer as a wrong page or without the
	// person's PIN or fingerprint.
	origin     string
	unverified bool
	// extensions are the client extension results sent with every answer.
	extensions map[string]any
}

func newSoftKey(t *testing.T) *softKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	return &softKey{id: id[:], key: key, origin: testPublicURL, extensions: map[string]any{}}
}

func b64(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (k *softKey) clientData(t *testing.T, kind string, challenge []byte) []byte {
	t.Helper()
	return mustJSON(t, map[string]any{"type": kind, "challenge": b64(challenge), "origin": k.origin, "crossOrigin": false})
}

func (k *softKey) authData(rpID string, attested []byte) []byte {
	flags := byte(protocol.FlagUserPresent)
	if !k.unverified {
		flags |= byte(protocol.FlagUserVerified)
	}
	if attested != nil {
		flags |= byte(protocol.FlagAttestedCredentialData)
	}
	hash := sha256.Sum256([]byte(rpID))
	data := append(hash[:], flags)
	data = binary.BigEndian.AppendUint32(data, k.count)
	return append(data, attested...)
}

func (k *softKey) register(t *testing.T, options *protocol.CredentialCreation) []byte {
	t.Helper()
	handle, ok := options.Response.User.ID.(protocol.URLEncodedBase64)
	if !ok {
		t.Fatalf("user handle is a %T", options.Response.User.ID)
	}
	k.handle = handle
	point, err := k.key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
	if err != nil {
		t.Fatal(err)
	}
	attested := binary.BigEndian.AppendUint16(slices.Repeat([]byte{0}, 16), uint16(len(k.id)))
	attested = append(append(attested, k.id...), cose...)
	object, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(options.Response.RelyingParty.ID, attested)})
	if err != nil {
		t.Fatal(err)
	}
	return mustJSON(t, map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "clientExtensionResults": k.extensions,
		"response": map[string]any{"clientDataJSON": b64(k.clientData(t, "webauthn.create", options.Response.Challenge)), "attestationObject": b64(object)}})
}

func (k *softKey) sign(t *testing.T, options *protocol.CredentialAssertion) []byte {
	t.Helper()
	k.count++
	clientData := k.clientData(t, "webauthn.get", options.Response.Challenge)
	authData := k.authData(options.Response.RelyingPartyID, nil)
	clientHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(slices.Clone(authData), clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return mustJSON(t, map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "clientExtensionResults": k.extensions,
		"response": map[string]any{"clientDataJSON": b64(clientData), "authenticatorData": b64(authData), "signature": b64(signature), "userHandle": b64(k.handle)}})
}

func (e *factorEnv) addPasskey(t *testing.T, user *models.User, key *softKey) *Passkey {
	t.Helper()
	ctx := e.addedCtx(t, "/api/v2/account/passkeys", &user.ID)
	actor := e.actor(t, user)
	start, err := e.svc.BeginPasskeyRegistration(ctx, actor)
	if err != nil {
		t.Fatalf("begin registration: %v", err)
	}
	passkey, err := e.svc.FinishPasskeyRegistration(ctx, actor, start.Challenge, "Phone", key.register(t, start.Options))
	if err != nil {
		t.Fatalf("finish registration: %v", err)
	}
	return passkey
}

func (e *factorEnv) passkeySignIn(t *testing.T, key *softKey) (*models.User, error) {
	t.Helper()
	start, err := e.svc.BeginPasskeySignIn(t.Context())
	if err != nil {
		t.Fatalf("begin sign-in: %v", err)
	}
	_, user, err := e.svc.SignInWithPasskey(t.Context(), PasskeySignIn{Challenge: start.Challenge, Response: key.sign(t, start.Options), DeviceName: "test"})
	return user, err
}

// Browsers and password managers may report extension results nobody asked
// for. They carry nothing the server relies on, so they refuse nothing.
func passkeyUnrequestedExtensions(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	key.extensions = map[string]any{"credProps": map[string]any{"rk": true}}
	env.addPasskey(t, user, key)
	signedIn, err := env.passkeySignIn(t, key)
	if err != nil || signedIn == nil || signedIn.ID != user.ID {
		t.Fatalf("sign-in = %v, %v", signedIn, err)
	}
}

func TestPasskeyDB(t *testing.T) {
	env := newFactorEnv(t, "passkey")
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *factorEnv, *models.User, *softKey)
	}{
		{"signs in by itself", passkeySignsIn},
		{"answers the second step", passkeySecondStep},
		{"refused answers", passkeyRefusals},
		{"registration rules", passkeyRegistrationRules},
		{"rename and remove", passkeyRenameRemove},
		{"another public address", passkeyOtherAddress},
		{"unrequested extension results", passkeyUnrequestedExtensions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := env.localAccount(t, "passkey-"+uuid.NewString()[:8], models.RoleUser)
			tc.run(t, env, user, newSoftKey(t))
		})
	}
}

func passkeySignsIn(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	env.addPasskey(t, user, key)
	audittest.One(t, env.pool, auditmutation.ActionPasskeyAdded, auditmutation.TargetUser, strconv.Itoa(user.ID))
	// A passkey alone leaves the password sign-in as it was.
	if _, _, err := env.svc.Login(t.Context(), user.Username, externalSignInPassword, "test", ""); err != nil {
		t.Fatalf("password sign-in with only a passkey added: %v", err)
	}
	// With two-step on, a passkey still signs in by itself.
	env.twoStep(t, user)
	for range 2 {
		if got, err := env.passkeySignIn(t, key); err != nil || got.ID != user.ID {
			t.Fatalf("passkey sign-in = %v, %v", got, err)
		}
	}
	status, err := env.svc.SecondFactorsOf(t.Context(), user.ID)
	if err != nil || len(status.Passkeys) != 1 || status.Passkeys[0].LastUsedAt == nil {
		t.Fatalf("status = %+v, %v", status, err)
	}
	start, err := env.svc.BeginPasskeySignIn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	answer := PasskeySignIn{Challenge: start.Challenge, Response: key.sign(t, start.Options)}
	if _, _, err := env.svc.SignInWithPasskey(t.Context(), answer); err != nil {
		t.Fatal(err)
	}
	_, _, err = env.svc.SignInWithPasskey(t.Context(), answer)
	wantErr(t, "the same answer again", err, ErrSecondFactorChallengeInvalid)

	env.exec(t, `UPDATE users SET enabled = false WHERE id = $1`, user.ID)
	if _, err := env.passkeySignIn(t, key); err == nil {
		t.Fatal("a disabled account signed in with a passkey")
	}
	env.exec(t, `UPDATE users SET enabled = true, local_password_login_enabled = false WHERE id = $1`, user.ID)
	if _, err := env.passkeySignIn(t, key); err == nil {
		t.Fatal("a passkey signed in to an account whose local sign-in is off")
	}
}

func passkeySecondStep(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	env.twoStep(t, user)
	env.addPasskey(t, user, key)
	required := env.passwordStep(t, user)
	if !slices.Contains(required.Methods, SecondFactorPasskey) {
		t.Fatalf("methods = %v, want a passkey among them", required.Methods)
	}
	wrongPerson := env.localAccount(t, "passkey-wrong-"+uuid.NewString()[:8], models.RoleUser)
	otherKey := newSoftKey(t)
	env.addPasskey(t, wrongPerson, otherKey)

	options, err := env.svc.SecondStepPasskeyOptions(t.Context(), required.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.complete(t, SecondFactorAnswer{Challenge: required.Challenge, Passkey: otherKey.sign(t, options)}); err == nil {
		t.Fatal("another account's passkey answered the second step")
	}
	if options, err = env.svc.SecondStepPasskeyOptions(t.Context(), required.Challenge); err != nil {
		t.Fatal(err)
	}
	if err := env.complete(t, SecondFactorAnswer{Challenge: required.Challenge, Passkey: key.sign(t, options)}); err != nil {
		t.Fatalf("the account's passkey: %v", err)
	}
}

func passkeyRefusals(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	env.addPasskey(t, user, key)
	for name, change := range map[string]func(*softKey){
		"another site's page":      func(k *softKey) { k.origin = "https://prairie.example.test.evil.test" },
		"no PIN or fingerprint":    func(k *softKey) { k.unverified = true },
		"another account's handle": func(k *softKey) { k.handle = []byte("someone else entirely") },
		"no handle":                func(k *softKey) { k.handle = nil },
		"another private key":      func(k *softKey) { k.key = newSoftKey(t).key },
		"an unknown passkey":       func(k *softKey) { k.id = newSoftKey(t).id },
		"a cloned key's counter":   func(k *softKey) { k.count = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := env.passkeySignIn(t, key); err != nil {
				t.Fatalf("before the change: %v", err)
			}
			forged := *key
			change(&forged)
			_, err := env.passkeySignIn(t, &forged)
			wantErr(t, name, err, ErrPasskeyInvalid)
		})
	}
}

func passkeyRegistrationRules(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	ctx := env.addedCtx(t, "/api/v2/account/passkeys", &user.ID)
	actor := env.actor(t, user)
	start, err := env.svc.BeginPasskeyRegistration(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	// The challenge belongs to the account that asked for it.
	stranger := env.localAccount(t, "passkey-stranger-"+uuid.NewString()[:8], models.RoleUser)
	response := key.register(t, start.Options)
	if _, err := env.svc.FinishPasskeyRegistration(ctx, env.actor(t, stranger), start.Challenge, "Phone", response); !errors.Is(err, ErrSecondFactorChallengeInvalid) {
		t.Fatalf("another account finishing the registration = %v", err)
	}
	if start, err = env.svc.BeginPasskeyRegistration(ctx, actor); err != nil {
		t.Fatal(err)
	}
	key.unverified = true
	if _, err := env.svc.FinishPasskeyRegistration(ctx, actor, start.Challenge, "Phone", key.register(t, start.Options)); !errors.Is(err, ErrPasskeyInvalid) {
		t.Fatalf("a passkey without a PIN or fingerprint = %v", err)
	}
	key.unverified = false
	wrong := actor
	wrong.Password = "not the password"
	if _, err := env.svc.BeginPasskeyRegistration(ctx, wrong); !errors.Is(err, ErrCurrentPasswordInvalid) {
		t.Fatalf("a wrong password = %v", err)
	}
	env.addPasskey(t, user, key)
	env.exec(t, `INSERT INTO auth_passkeys (id, user_id, credential_id, user_handle, credential, name, rp_id)
		SELECT gen_random_uuid(), user_id, convert_to('filler-' || $1::int || '-' || n, 'UTF8'), user_handle, credential, 'Filler', rp_id
		FROM auth_passkeys, generate_series(2, $2::int) n WHERE user_id = $1`, user.ID, passkeyLimit)
	if _, err := env.svc.BeginPasskeyRegistration(ctx, actor); !errors.Is(err, ErrPasskeyLimit) {
		t.Fatalf("one passkey too many = %v", err)
	}
}

func passkeyRenameRemove(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	passkey := env.addPasskey(t, user, key)
	ctx := env.addedCtx(t, "/api/v2/account/passkeys/{passkey_id}/remove", &user.ID)
	actor := env.actor(t, user)
	stranger := env.actor(t, env.localAccount(t, "passkey-stranger-"+uuid.NewString()[:8], models.RoleUser))
	wantErr(t, "renaming another account's passkey", env.svc.RenamePasskey(ctx, stranger, passkey.ID, "Mine"), ErrPasskeyNotFound)
	wantErr(t, "removing another account's passkey", env.svc.RemovePasskey(ctx, stranger, passkey.ID), ErrPasskeyNotFound)
	wantErr(t, "an empty name", env.svc.RenamePasskey(ctx, actor, passkey.ID, "  "), ErrPasskeyName)
	if err := env.svc.RenamePasskey(ctx, actor, passkey.ID, " Laptop "); err != nil {
		t.Fatal(err)
	}
	status, err := env.svc.SecondFactorsOf(ctx, user.ID)
	if err != nil || len(status.Passkeys) != 1 || status.Passkeys[0].Name != "Laptop" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if err := env.svc.RemovePasskey(ctx, actor, passkey.ID); err != nil {
		t.Fatal(err)
	}
	audittest.One(t, env.pool, auditmutation.ActionPasskeyRemoved, auditmutation.TargetUser, strconv.Itoa(user.ID))
	_, err = env.passkeySignIn(t, key)
	wantErr(t, "a removed passkey", err, ErrPasskeyInvalid)
}

// A passkey belongs to the address it was made on; without a usable address
// none can be used, and a code still works.
func passkeyOtherAddress(t *testing.T, env *factorEnv, user *models.User, key *softKey) {
	app := env.twoStep(t, user)
	env.addPasskey(t, user, key)
	defer env.publicURL(t, testPublicURL)
	env.publicURL(t, "https://moved.example.test")
	key.origin = "https://moved.example.test"
	_, err := env.passkeySignIn(t, key)
	wantErr(t, "a passkey from the old address", err, ErrPasskeyInvalid)
	env.publicURL(t, "http://192.0.2.4:8080")
	if _, err := env.svc.BeginPasskeySignIn(t.Context()); !errors.Is(err, ErrPasskeysUnavailable) {
		t.Fatalf("passkeys without a usable address = %v", err)
	}
	required := env.passwordStep(t, user)
	if slices.Contains(required.Methods, SecondFactorPasskey) {
		t.Fatalf("methods = %v, want no passkey", required.Methods)
	}
	if err := env.complete(t, SecondFactorAnswer{Challenge: required.Challenge, TOTPCode: env.code(t, user, app)}); err != nil {
		t.Fatal(err)
	}
}
