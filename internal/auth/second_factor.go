package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/secret"
)

// Two-step sign-in and passkeys for accounts that sign in with a local
// password. docs/architecture/second-factors.md holds the design.

const (
	secondFactorChallengeTTL = 5 * time.Minute
	// secondFactorWrongAnswerLimit is how many wrong answers end a challenge,
	// after which the password has to be entered again.
	secondFactorWrongAnswerLimit = 5

	// totpWrongCodeLimit is how many wrong codes in a row, over any number of
	// challenges, lock an account's authenticator app.
	totpWrongCodeLimit = 10
	totpLockBase       = 15 * time.Minute
	totpLockMax        = 24 * time.Hour
)

const (
	challengeSecondStep          = "second_step"
	challengePasskeySignIn       = "passkey_sign_in"
	challengePasskeyRegistration = "passkey_registration"
)

// SecondFactorMethod is one way to answer the second step of a sign-in.
type SecondFactorMethod string

const (
	SecondFactorTOTP         SecondFactorMethod = "totp"
	SecondFactorRecoveryCode SecondFactorMethod = "recovery_code"
	SecondFactorPasskey      SecondFactorMethod = "passkey"
)

var (
	// ErrSecondFactorRequired matches every *SecondFactorRequiredError.
	ErrSecondFactorRequired = errors.New("a second sign-in step is required")
	// ErrSecondFactorChallengeInvalid means the challenge is unknown, used,
	// expired or out of date, so the sign-in has to start again.
	ErrSecondFactorChallengeInvalid = errors.New("this sign-in step has expired")
	ErrSecondFactorCodeInvalid      = errors.New("the code is not valid")
	// ErrSecondFactorsUnavailable means this server can't store an
	// authenticator secret.
	ErrSecondFactorsUnavailable = errors.New("two-step sign-in is not available on this server")
	ErrTwoStepAlreadyOn         = errors.New("two-step sign-in is already on")
	ErrTwoStepNotOn             = errors.New("two-step sign-in is not on")
)

// SecondFactorRequiredError refuses a correct password until the second step is
// answered. Challenge is empty for a client that can only send a password.
type SecondFactorRequiredError struct {
	Challenge string
	ExpiresAt time.Time
	Methods   []SecondFactorMethod
}

func (e *SecondFactorRequiredError) Error() string { return ErrSecondFactorRequired.Error() }

func (e *SecondFactorRequiredError) Is(target error) bool { return target == ErrSecondFactorRequired }

// SecondFactorLockedError refuses authenticator codes after too many wrong
// ones. Recovery codes and passkeys still work.
type SecondFactorLockedError struct{ RetryAfter time.Duration }

func (e *SecondFactorLockedError) Error() string {
	return "too many wrong codes, so authenticator codes are paused"
}

// SetSecretCipher provides the cipher for authenticator secrets. Without it no
// account can turn two-step sign-in on.
func (s *Service) SetSecretCipher(cipher *secret.Cipher) { s.secretCipher = cipher }

func totpSecretAAD(userID int) string {
	return secret.RowAAD("auth_totp_factors", "secret_ciphertext", strconv.Itoa(userID))
}

// passwordDigest ties a challenge to the password that was entered for it.
func passwordDigest(user *models.User) []byte {
	sum := sha256.Sum256([]byte(user.PasswordHash))
	return sum[:]
}

func twoStepOn(ctx context.Context, db rowQuerier, userID int) (bool, error) {
	var on bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM auth_totp_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL)`, userID).Scan(&on); err != nil {
		return false, fmt.Errorf("checking two-step sign-in: %w", err)
	}
	return on, nil
}

// requireSecondFactor runs in the sign-in transaction once the password has
// passed every other check. It returns nil when the account may sign in with
// its password alone. Otherwise the caller commits the challenge and refuses.
func (s *Service) requireSecondFactor(ctx context.Context, tx pgx.Tx, user *models.User, passwordOnly bool) (*SecondFactorRequiredError, error) {
	on, err := twoStepOn(ctx, tx, user.ID)
	if err != nil || !on {
		return nil, err
	}
	if passwordOnly {
		return &SecondFactorRequiredError{}, nil
	}
	methods, err := s.secondFactorMethods(ctx, tx, user.ID)
	if err != nil {
		return nil, err
	}
	token, expiresAt, err := insertSecondFactorChallenge(ctx, tx, challengeSecondStep, user, nil)
	if err != nil {
		return nil, err
	}
	return &SecondFactorRequiredError{Challenge: token, ExpiresAt: expiresAt, Methods: methods}, nil
}

func (s *Service) secondFactorMethods(ctx context.Context, tx pgx.Tx, userID int) ([]SecondFactorMethod, error) {
	methods := []SecondFactorMethod{SecondFactorTOTP}
	party, err := readRelyingParty(ctx, tx)
	switch {
	case errors.Is(err, ErrPasskeysUnavailable):
	case err != nil:
		return nil, err
	default:
		var usable bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM auth_passkeys WHERE user_id = $1 AND rp_id = $2)`, userID, party.id).Scan(&usable); err != nil {
			return nil, fmt.Errorf("checking passkeys: %w", err)
		}
		if usable {
			methods = append(methods, SecondFactorPasskey)
		}
	}
	var codesLeft int
	if err := tx.QueryRow(ctx, `SELECT cardinality(recovery_code_hashes)
		FROM auth_totp_factors WHERE user_id = $1`, userID).Scan(&codesLeft); err != nil {
		return nil, fmt.Errorf("counting recovery codes: %w", err)
	}
	if codesLeft > 0 {
		methods = append(methods, SecondFactorRecoveryCode)
	}
	return methods, nil
}

// insertSecondFactorChallenge stores a challenge and returns its token, of
// which only the hash is kept. user is nil for a sign-in that starts with a
// passkey, where the account isn't known yet.
func insertSecondFactorChallenge(ctx context.Context, tx rowQuerier, purpose string, user *models.User, session *webauthn.SessionData) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generating sign-in challenge: %w", err)
	}
	var userID *int
	var digest []byte
	if user != nil {
		userID, digest = &user.ID, passwordDigest(user)
	}
	encoded, err := encodeWebAuthnSession(session)
	if err != nil {
		return "", time.Time{}, err
	}
	hash := sha256.Sum256(raw)
	var expiresAt time.Time
	if err := tx.QueryRow(ctx, `INSERT INTO auth_second_factor_challenges
			(token_hash, purpose, user_id, password_digest, webauthn_session, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, clock_timestamp(), clock_timestamp() + make_interval(secs => $6))
		RETURNING expires_at`,
		hash[:], purpose, userID, digest, encoded, secondFactorChallengeTTL.Seconds()).Scan(&expiresAt); err != nil {
		return "", time.Time{}, fmt.Errorf("storing sign-in challenge: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), expiresAt, nil
}

func encodeWebAuthnSession(session *webauthn.SessionData) (*string, error) {
	if session == nil {
		return nil, nil
	}
	raw, err := json.Marshal(session)
	if err != nil {
		return nil, fmt.Errorf("encoding passkey session: %w", err)
	}
	encoded := string(raw)
	return &encoded, nil
}

func challengeTokenHash(token string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrSecondFactorChallengeInvalid
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

type secondFactorChallenge struct {
	tokenHash      []byte
	userID         int
	passwordDigest []byte
	session        *webauthn.SessionData
	wrongAnswers   int
}

// lockUserChallenge locks a live challenge that belongs to an account. Callers
// that also need the account row lock that first.
func lockUserChallenge(ctx context.Context, tx pgx.Tx, tokenHash []byte, purpose string) (*secondFactorChallenge, error) {
	challenge := &secondFactorChallenge{tokenHash: tokenHash}
	var session []byte
	err := tx.QueryRow(ctx, `SELECT user_id, password_digest, webauthn_session, wrong_answers
		FROM auth_second_factor_challenges
		WHERE token_hash = $1 AND purpose = $2 AND user_id IS NOT NULL AND expires_at > clock_timestamp()
		FOR UPDATE`, tokenHash, purpose).
		Scan(&challenge.userID, &challenge.passwordDigest, &session, &challenge.wrongAnswers)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSecondFactorChallengeInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("reading sign-in challenge: %w", err)
	}
	if session != nil {
		challenge.session = &webauthn.SessionData{}
		if err := json.Unmarshal(session, challenge.session); err != nil {
			return nil, fmt.Errorf("decoding passkey session: %w", err)
		}
	}
	return challenge, nil
}

func (c *secondFactorChallenge) delete(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `DELETE FROM auth_second_factor_challenges WHERE token_hash = $1`, c.tokenHash); err != nil {
		return fmt.Errorf("ending sign-in challenge: %w", err)
	}
	return nil
}

// countWrongAnswer also drops the passkey session, so each passkey attempt
// signs a fresh challenge.
func (c *secondFactorChallenge) countWrongAnswer(ctx context.Context, tx pgx.Tx) error {
	if c.wrongAnswers+1 >= secondFactorWrongAnswerLimit {
		return c.delete(ctx, tx)
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_second_factor_challenges
		SET wrong_answers = wrong_answers + 1, webauthn_session = NULL WHERE token_hash = $1`, c.tokenHash); err != nil {
		return fmt.Errorf("counting a wrong answer: %w", err)
	}
	return nil
}

// SecondFactorAnswer answers the second step of a sign-in with exactly one of
// TOTPCode, RecoveryCode and Passkey, the browser's assertion as JSON.
type SecondFactorAnswer struct {
	Challenge    string
	TOTPCode     string
	RecoveryCode string
	Passkey      []byte
	DeviceName   string
	IP           string
}

// CompleteSecondFactor finishes a sign-in whose password was already accepted.
// Everything the password step checked is checked again, since the account may
// have changed in between.
func (s *Service) CompleteSecondFactor(ctx context.Context, in SecondFactorAnswer) (*TokenPair, *models.User, error) {
	tokenHash, err := challengeTokenHash(in.Challenge)
	if err != nil {
		return nil, nil, err
	}
	userID, err := s.challengeAccount(ctx, tokenHash, challengeSecondStep)
	if err != nil {
		return nil, nil, err
	}
	var user *models.User
	var refusal error
	session := s.newPasswordSession(in.DeviceName, in.IP)
	err = pgx.BeginFunc(ctx, s.users.pool, func(tx pgx.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if IsNotFound(err) {
			return ErrSecondFactorChallengeInvalid
		}
		if err != nil {
			return err
		}
		challenge, err := lockUserChallenge(ctx, tx, tokenHash, challengeSecondStep)
		if err != nil {
			return err
		}
		if !bytes.Equal(challenge.passwordDigest, passwordDigest(current)) {
			return ErrSecondFactorChallengeInvalid
		}
		if err := localSignInAllowed(ctx, tx, current); err != nil {
			return err
		}
		on, err := twoStepOn(ctx, tx, current.ID)
		if err != nil {
			return err
		}
		if !on {
			return ErrSecondFactorChallengeInvalid
		}
		refusal, err = s.checkSecondFactor(ctx, tx, current, challenge, in)
		if err != nil {
			return err
		}
		if refusal != nil {
			// The refusal commits, so that wrong answers count. Codes refused
			// during a pause weren't looked at and don't.
			var locked *SecondFactorLockedError
			if errors.As(refusal, &locked) {
				return nil
			}
			return challenge.countWrongAnswer(ctx, tx)
		}
		if err := challenge.delete(ctx, tx); err != nil {
			return err
		}
		user = current
		session.UserID = current.ID
		return s.sessions.createWithQuerier(ctx, tx, session)
	})
	if err == nil {
		err = refusal
	}
	if err != nil {
		return nil, nil, err
	}
	return s.finishLocalSignIn(ctx, user, session)
}

// challengeAccount reads whose challenge it is, so the account row can be
// locked before the challenge.
func (s *Service) challengeAccount(ctx context.Context, tokenHash []byte, purpose string) (int, error) {
	var userID int
	err := s.users.pool.QueryRow(ctx, `SELECT user_id FROM auth_second_factor_challenges
		WHERE token_hash = $1 AND purpose = $2 AND user_id IS NOT NULL AND expires_at > clock_timestamp()`,
		tokenHash, purpose).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrSecondFactorChallengeInvalid
	}
	if err != nil {
		return 0, fmt.Errorf("reading sign-in challenge: %w", err)
	}
	return userID, nil
}

// localSignInAllowed is what loginWithProvider requires of a locked account
// besides the right password.
func localSignInAllowed(ctx context.Context, tx pgx.Tx, user *models.User) error {
	if !user.LocalPasswordLoginEnabled {
		return ErrInvalidCredentials
	}
	if !user.Enabled {
		return ErrUserDisabled
	}
	if !user.BreakGlass {
		if err := lockServerSettings(ctx, tx); err != nil {
			return err
		}
	}
	return localPasswordPolicy(ctx, tx, user)
}

func (s *Service) newPasswordSession(deviceName, ip string) models.AuthSession {
	return models.AuthSession{
		ID:         uuid.New().String(),
		DeviceName: deviceName,
		IPAddress:  ip,
		ExpiresAt:  time.Now().Add(s.jwt.RefreshExpiry()),
		OpenedVia:  models.SessionOpenedPassword,
	}
}

func (s *Service) finishLocalSignIn(ctx context.Context, user *models.User, session models.AuthSession) (*TokenPair, *models.User, error) {
	tokens, err := s.generateTokenPair(Claims{
		UserID:                 user.ID,
		Role:                   user.Role,
		SessionID:              session.ID,
		PasswordChangeRequired: user.PasswordChangeRequired,
	})
	if err != nil {
		return nil, nil, err
	}
	s.trustSignInSource(ctx, user)
	return tokens, user, nil
}

// checkSecondFactor returns why an answer is refused, or an error when it
// couldn't be checked.
func (s *Service) checkSecondFactor(ctx context.Context, tx pgx.Tx, user *models.User, challenge *secondFactorChallenge, in SecondFactorAnswer) (refusal, err error) {
	switch {
	case len(in.Passkey) > 0:
		return s.checkSecondStepPasskey(ctx, tx, user, challenge, in.Passkey)
	case in.RecoveryCode != "":
		return spendRecoveryCode(ctx, tx, user.ID, in.RecoveryCode)
	default:
		return s.checkTOTP(ctx, tx, user.ID, in.TOTPCode)
	}
}

// checkTOTP judges a code against the account's authenticator, confirmed or
// still being set up, and records the outcome. The caller holds the account
// row, which serializes attempts.
func (s *Service) checkTOTP(ctx context.Context, tx pgx.Tx, userID int, code string) (refusal, err error) {
	if s.secretCipher == nil {
		return nil, ErrSecondFactorsUnavailable
	}
	var ciphertext string
	var lastUsed int64
	var wrongCodes int
	var lockedFor float64
	err = tx.QueryRow(ctx, `SELECT secret_ciphertext, last_used_step, wrong_codes,
			GREATEST(COALESCE(EXTRACT(EPOCH FROM locked_until - clock_timestamp()), 0), 0)::float8
		FROM auth_totp_factors WHERE user_id = $1 FOR UPDATE`, userID).
		Scan(&ciphertext, &lastUsed, &wrongCodes, &lockedFor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTwoStepNotOn
	}
	if err != nil {
		return nil, fmt.Errorf("reading the authenticator: %w", err)
	}
	if lockedFor > 0 {
		return &SecondFactorLockedError{RetryAfter: time.Duration(lockedFor * float64(time.Second))}, nil
	}
	encoded, err := s.secretCipher.Decrypt(ciphertext, totpSecretAAD(userID))
	if err != nil {
		return nil, fmt.Errorf("decrypting the authenticator secret: %w", err)
	}
	key, err := unpaddedBase32.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decoding the authenticator secret: %w", err)
	}
	step, ok := matchTOTP(key, code, time.Now(), lastUsed)
	if !ok {
		wrongCodes++
		var lock *float64
		if pause := totpLockDuration(wrongCodes); pause > 0 {
			seconds := pause.Seconds()
			lock = &seconds
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_totp_factors
			SET wrong_codes = $2, locked_until = clock_timestamp() + make_interval(secs => $3::float8)
			WHERE user_id = $1`, userID, wrongCodes, lock); err != nil {
			return nil, fmt.Errorf("counting a wrong code: %w", err)
		}
		return ErrSecondFactorCodeInvalid, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_totp_factors
		SET last_used_step = $2, wrong_codes = 0, locked_until = NULL WHERE user_id = $1`, userID, step); err != nil {
		return nil, fmt.Errorf("recording the used code: %w", err)
	}
	return nil, nil
}

// totpLockDuration is how long codes are paused after this many wrong ones in a
// row: 15 minutes at the limit, doubling with each further one up to a day.
func totpLockDuration(wrongCodes int) time.Duration {
	if wrongCodes < totpWrongCodeLimit {
		return 0
	}
	pause := totpLockBase
	for range wrongCodes - totpWrongCodeLimit {
		if pause *= 2; pause >= totpLockMax {
			return totpLockMax
		}
	}
	return pause
}

func spendRecoveryCode(ctx context.Context, tx pgx.Tx, userID int, code string) (refusal, err error) {
	hash, ok := recoveryCodeHash(code)
	if !ok {
		return ErrSecondFactorCodeInvalid, nil
	}
	tag, err := tx.Exec(ctx, `UPDATE auth_totp_factors
		SET recovery_code_hashes = array_remove(recovery_code_hashes, $2::bytea)
		WHERE user_id = $1 AND confirmed_at IS NOT NULL AND $2::bytea = ANY (recovery_code_hashes)`, userID, hash)
	if err != nil {
		return nil, fmt.Errorf("spending a recovery code: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrSecondFactorCodeInvalid, nil
	}
	return nil, nil
}
