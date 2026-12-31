package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/prairie-server/prairie-server/internal/auditmutation"
	"github.com/prairie-server/prairie-server/internal/models"
)

const (
	passkeyLimit         = 20
	passkeyNameMaxLength = 64

	auditFieldPasskey = "passkey"
	auditFieldTwoStep = "two_step"
)

var (
	// ErrPasskeyNotFound also covers a passkey of another account.
	ErrPasskeyNotFound = errors.New("passkey not found")
	// ErrPasskeyLimit refuses a passkey beyond the per-account limit.
	ErrPasskeyLimit = errors.New("this account has the most passkeys it can have")
	// ErrPasskeyName refuses an empty or overlong passkey name.
	ErrPasskeyName = errors.New("a passkey name has 1 to 64 characters")
	// ErrTwoStepSetupNotStarted refuses a confirming code with no setup to confirm.
	ErrTwoStepSetupNotStarted = errors.New("authenticator setup has not been started")
)

// SecondFactorActor is who changes their own account's factors: a login session
// acting as the household's main profile. Password is the account's current one,
// for the changes that ask for it.
type SecondFactorActor struct {
	Claims   *Claims
	Acting   ActingProfile
	Password string
}

// Passkey is a registered passkey as its owner sees it.
type Passkey struct {
	ID         string
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	// Usable is false for a passkey made for an earlier public address.
	Usable bool
}

// SecondFactorStatus describes an account's two-step sign-in and passkeys.
type SecondFactorStatus struct {
	// Allowed reports whether the account signs in with a local password now,
	// which setting up either needs.
	Allowed           bool
	TOTPAvailable     bool
	TwoStepOn         bool
	TwoStepSince      *time.Time
	RecoveryCodesLeft int
	// RelyingPartyID is empty while the server's public address can't carry passkeys.
	RelyingPartyID string
	Passkeys       []Passkey
}

// SecondFactorsOf reads the status of one account.
func (s *Service) SecondFactorsOf(ctx context.Context, userID int) (*SecondFactorStatus, error) {
	status := &SecondFactorStatus{TOTPAvailable: s.secretCipher != nil, Passkeys: []Passkey{}}
	err := pgx.BeginTxFunc(ctx, s.users.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		party, err := readRelyingParty(ctx, tx)
		switch {
		case err == nil:
			status.RelyingPartyID = party.id
		case !errors.Is(err, ErrPasskeysUnavailable):
			return err
		}
		err = tx.QueryRow(ctx, `SELECT confirmed_at, cardinality(recovery_code_hashes)
			FROM auth_totp_factors WHERE user_id = $1 AND confirmed_at IS NOT NULL`, userID).
			Scan(&status.TwoStepSince, &status.RecoveryCodesLeft)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("reading two-step sign-in: %w", err)
		}
		status.TwoStepOn = err == nil
		rows, err := tx.Query(ctx, `SELECT id::text, name, created_at, last_used_at, rp_id = $2
			FROM auth_passkeys WHERE user_id = $1 ORDER BY created_at, id`, userID, status.RelyingPartyID)
		if err != nil {
			return fmt.Errorf("listing passkeys: %w", err)
		}
		status.Passkeys, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Passkey])
		if err != nil {
			return fmt.Errorf("listing passkeys: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	switch err := enrolmentRefusal(ctx, s.users.pool, user); {
	case err == nil:
		status.Allowed = true
	case !errors.Is(err, ErrPasswordLoginDisabled) && !errors.Is(err, ErrLocalLoginDisabled) && !errors.Is(err, ErrNotPermitted):
		return nil, err
	}
	return status, nil
}

// PasskeysAvailable returns the host passkeys belong to, or "" while the
// server's public address can't carry them.
func (s *Service) PasskeysAvailable(ctx context.Context) (string, error) {
	party, err := readRelyingParty(ctx, s.users.pool)
	if errors.Is(err, ErrPasskeysUnavailable) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return party.id, nil
}

// enrolmentRefusal is why an account may not set up a factor: factors only
// guard a local password sign-in.
func enrolmentRefusal(ctx context.Context, db rowQuerier, user *models.User) error {
	if !user.HasLocalPassword() {
		return ErrPasswordLoginDisabled
	}
	return localPasswordPolicy(ctx, db, user)
}

type secondFactorChange struct {
	enroll        bool
	checkPassword bool
}

// changeSecondFactors runs change under the account's row lock, once the session
// and the main profile hold up. A refusal still commits, so a wrong code counts.
func (s *Service) changeSecondFactors(ctx context.Context, actor SecondFactorActor, opts secondFactorChange,
	change func(tx pgx.Tx, user *models.User) (audit *auditmutation.Entry, refusal, err error),
) error {
	if !actor.Claims.IsOwnLoginSession() {
		return NotOwnSessionError(actor.Claims)
	}
	userID := actor.Claims.UserID
	var confirmed *models.User
	if opts.checkPassword {
		// The hash is slow, so it runs before the lock.
		user, err := confirmLocalPassword(ctx, s.users, userID, actor.Password)
		if errors.Is(err, ErrLinkTicketPassword) {
			return ErrCurrentPasswordInvalid
		}
		if err != nil {
			return err
		}
		confirmed = user
	}
	var audit *auditmutation.Entry
	var refusal error
	err := pgx.BeginFunc(ctx, s.users.pool, func(tx pgx.Tx) error {
		// The account is its own only actor here, so this lock covers the audit
		// row's; see AddPassword.
		user, err := lockEnabledUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if confirmed != nil && !bytes.Equal(passwordDigest(confirmed), passwordDigest(user)) {
			return ErrCurrentPasswordInvalid
		}
		if opts.enroll {
			if err := lockServerSettings(ctx, tx); err != nil {
				return err
			}
			if err := enrolmentRefusal(ctx, tx, user); err != nil {
				return err
			}
		}
		if err := recheckActingProfile(ctx, tx, userID, actor.Acting); err != nil {
			return err
		}
		chain, err := sessionProviderChainOf(ctx, tx, actor.Claims.SessionID, userID)
		if err != nil {
			return err
		}
		if chain.outlivedProvider() {
			return ErrSessionIdentityGone
		}
		audit, refusal, err = change(tx, user)
		return err
	})
	if err != nil {
		return err
	}
	auditmutation.CommitMutation(ctx, audit)
	return refusal
}

func recordSecondFactorAudit(ctx context.Context, tx pgx.Tx, action string, userID int, changes []auditmutation.Change) (*auditmutation.Entry, error) {
	return auditmutation.RecordMutation(ctx, tx, action, auditmutation.TargetUser, strconv.Itoa(userID), http.StatusOK, changes)
}

// TOTPSetup is what an authenticator app needs. It is shown once.
type TOTPSetup struct {
	Secret string
	URI    string
}

// BeginTOTP starts, or restarts, setting up an authenticator app. Sign-in
// doesn't change until ConfirmTOTP.
func (s *Service) BeginTOTP(ctx context.Context, actor SecondFactorActor) (*TOTPSetup, error) {
	if s.secretCipher == nil {
		return nil, ErrSecondFactorsUnavailable
	}
	var setup *TOTPSetup
	err := s.changeSecondFactors(ctx, actor, secondFactorChange{enroll: true, checkPassword: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			key, err := newTOTPSecret()
			if err != nil {
				return nil, nil, err
			}
			encoded := unpaddedBase32.EncodeToString(key)
			ciphertext, err := s.secretCipher.Encrypt(encoded, totpSecretAAD(user.ID))
			if err != nil {
				return nil, nil, fmt.Errorf("encrypting the authenticator secret: %w", err)
			}
			tag, err := tx.Exec(ctx, `INSERT INTO auth_totp_factors (user_id, secret_ciphertext) VALUES ($1, $2)
				ON CONFLICT (user_id) DO UPDATE SET secret_ciphertext = EXCLUDED.secret_ciphertext,
					created_at = NOW(), last_used_step = 0, wrong_codes = 0, locked_until = NULL
				WHERE auth_totp_factors.confirmed_at IS NULL`, user.ID, ciphertext)
			if err != nil {
				return nil, nil, fmt.Errorf("storing the authenticator secret: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return nil, nil, ErrTwoStepAlreadyOn
			}
			issuer, err := readServerName(ctx, tx)
			if err != nil {
				return nil, nil, err
			}
			setup = &TOTPSetup{Secret: encoded, URI: totpProvisioningURI(key, issuer, user.Username)}
			return nil, nil, nil
		})
	if err != nil {
		return nil, err
	}
	return setup, nil
}

// ConfirmTOTP turns two-step sign-in on with a code from the new app, and
// returns the recovery codes, which are shown once.
func (s *Service) ConfirmTOTP(ctx context.Context, actor SecondFactorActor, code string) ([]string, error) {
	var codes []string
	err := s.changeSecondFactors(ctx, actor, secondFactorChange{enroll: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			on, err := twoStepOn(ctx, tx, user.ID)
			if err != nil {
				return nil, nil, err
			}
			if on {
				return nil, nil, ErrTwoStepAlreadyOn
			}
			refusal, err := s.checkTOTP(ctx, tx, user.ID, code)
			if errors.Is(err, ErrTwoStepNotOn) {
				return nil, nil, ErrTwoStepSetupNotStarted
			}
			if refusal != nil || err != nil {
				return nil, refusal, err
			}
			if codes, err = replaceRecoveryCodes(ctx, tx, user.ID); err != nil {
				return nil, nil, err
			}
			audit, err := recordSecondFactorAudit(ctx, tx, auditmutation.ActionTwoStepEnabled, user.ID, auditmutation.Created(auditFieldTwoStep, true))
			return audit, nil, err
		})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// replaceRecoveryCodes also confirms an authenticator that isn't yet.
func replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID int) ([]string, error) {
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_totp_factors
		SET recovery_code_hashes = $2, confirmed_at = COALESCE(confirmed_at, NOW())
		WHERE user_id = $1`, userID, hashes); err != nil {
		return nil, fmt.Errorf("storing recovery codes: %w", err)
	}
	return codes, nil
}

// RegenerateRecoveryCodes replaces every recovery code, spent or not.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, actor SecondFactorActor) ([]string, error) {
	var codes []string
	err := s.changeSecondFactors(ctx, actor, secondFactorChange{checkPassword: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			on, err := twoStepOn(ctx, tx, user.ID)
			if err != nil {
				return nil, nil, err
			}
			if !on {
				return nil, nil, ErrTwoStepNotOn
			}
			if codes, err = replaceRecoveryCodes(ctx, tx, user.ID); err != nil {
				return nil, nil, err
			}
			audit, err := recordSecondFactorAudit(ctx, tx, auditmutation.ActionRecoveryCodesReplaced, user.ID, auditmutation.SecretChanged("recovery_codes"))
			return audit, nil, err
		})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// RemoveTOTP turns two-step sign-in off, or abandons a setup. Its recovery codes
// go with it; passkeys stay.
func (s *Service) RemoveTOTP(ctx context.Context, actor SecondFactorActor) error {
	return s.changeSecondFactors(ctx, actor, secondFactorChange{checkPassword: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			var wasOn bool
			err := tx.QueryRow(ctx, `DELETE FROM auth_totp_factors WHERE user_id = $1 RETURNING confirmed_at IS NOT NULL`,
				user.ID).Scan(&wasOn)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && !wasOn) {
				return nil, nil, nil
			}
			if err != nil {
				return nil, nil, fmt.Errorf("turning two-step sign-in off: %w", err)
			}
			audit, err := recordSecondFactorAudit(ctx, tx, auditmutation.ActionTwoStepDisabled, user.ID, auditmutation.Removed(auditFieldTwoStep, true))
			return audit, nil, err
		})
}

// PasskeyRegistration is what the browser needs to create a passkey.
type PasskeyRegistration struct {
	Challenge string
	ExpiresAt time.Time
	Options   *protocol.CredentialCreation
}

// BeginPasskeyRegistration starts adding a passkey to the account.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, actor SecondFactorActor) (*PasskeyRegistration, error) {
	var started *PasskeyRegistration
	err := s.changeSecondFactors(ctx, actor, secondFactorChange{enroll: true, checkPassword: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			if err := checkPasskeyRoom(ctx, tx, user.ID); err != nil {
				return nil, nil, err
			}
			wa, loaded, err := passkeyRegistrant(ctx, tx, user)
			if err != nil {
				return nil, nil, err
			}
			if len(loaded.handle) == 0 {
				loaded.handle = make([]byte, 32)
				if _, err := rand.Read(loaded.handle); err != nil {
					return nil, nil, fmt.Errorf("generating a passkey handle: %w", err)
				}
			}
			options, session, err := wa.BeginRegistration(loaded, webauthn.WithExclusions(loaded.credentials.CredentialDescriptors()))
			if err != nil {
				return nil, nil, fmt.Errorf("starting a passkey registration: %w", err)
			}
			token, expiresAt, err := insertSecondFactorChallenge(ctx, tx, challengePasskeyRegistration, user, session)
			if err != nil {
				return nil, nil, err
			}
			started = &PasskeyRegistration{Challenge: token, ExpiresAt: expiresAt, Options: options}
			return nil, nil, nil
		})
	if err != nil {
		return nil, err
	}
	return started, nil
}

func checkPasskeyRoom(ctx context.Context, tx pgx.Tx, userID int) error {
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM auth_passkeys WHERE user_id = $1`, userID).Scan(&count); err != nil {
		return fmt.Errorf("counting passkeys: %w", err)
	}
	if count >= passkeyLimit {
		return ErrPasskeyLimit
	}
	return nil
}

func passkeyRegistrant(ctx context.Context, tx pgx.Tx, user *models.User) (*webauthn.WebAuthn, *passkeyUser, error) {
	party, err := readRelyingParty(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	wa, err := party.webAuthn()
	if err != nil {
		return nil, nil, err
	}
	loaded, err := loadPasskeyUser(ctx, tx, user, party.id)
	if err != nil {
		return nil, nil, err
	}
	return wa, loaded, nil
}

// FinishPasskeyRegistration stores the passkey the browser created. The password
// was checked when the registration began, and the challenge is bound to it.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, actor SecondFactorActor, token, name string, response []byte) (*Passkey, error) {
	name, err := cleanPasskeyName(name)
	if err != nil {
		return nil, err
	}
	tokenHash, err := challengeTokenHash(token)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return nil, ErrPasskeyInvalid
	}
	var added *Passkey
	err = s.changeSecondFactors(ctx, actor, secondFactorChange{enroll: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			challenge, err := lockUserChallenge(ctx, tx, tokenHash, challengePasskeyRegistration)
			if err != nil {
				return nil, nil, err
			}
			if challenge.userID != user.ID || challenge.session == nil || !bytes.Equal(challenge.passwordDigest, passwordDigest(user)) {
				return nil, nil, ErrSecondFactorChallengeInvalid
			}
			if err := challenge.delete(ctx, tx); err != nil {
				return nil, nil, err
			}
			if err := checkPasskeyRoom(ctx, tx, user.ID); err != nil {
				return nil, nil, err
			}
			wa, loaded, err := passkeyRegistrant(ctx, tx, user)
			if err != nil {
				return nil, nil, err
			}
			switch {
			case len(loaded.handle) == 0:
				loaded.handle = challenge.session.UserID
			case !bytes.Equal(loaded.handle, challenge.session.UserID):
				// Another registration finished first and fixed the handle.
				return nil, ErrSecondFactorChallengeInvalid, nil
			}
			credential, err := wa.CreateCredential(loaded, *challenge.session, parsed)
			if err != nil {
				return nil, ErrPasskeyInvalid, nil
			}
			if added, err = insertPasskey(ctx, tx, user.ID, loaded.handle, wa.Config.RPID, name, credential); err != nil {
				return nil, nil, err
			}
			if added == nil {
				return nil, ErrPasskeyInvalid, nil
			}
			audit, err := recordSecondFactorAudit(ctx, tx, auditmutation.ActionPasskeyAdded, user.ID,
				auditmutation.Created(auditFieldPasskey, added.ID))
			return audit, nil, err
		})
	if err != nil {
		return nil, err
	}
	return added, nil
}

// insertPasskey returns nil when the credential is already registered.
func insertPasskey(ctx context.Context, tx pgx.Tx, userID int, handle []byte, rpID, name string, credential *webauthn.Credential) (*Passkey, error) {
	encoded, _ := json.Marshal(credential) // Plain data, which always encodes.
	added := &Passkey{ID: uuid.NewString(), Name: name, Usable: true}
	err := tx.QueryRow(ctx, `INSERT INTO auth_passkeys (id, user_id, credential_id, user_handle, credential, name, rp_id)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
		ON CONFLICT (credential_id) DO NOTHING RETURNING created_at`,
		added.ID, userID, credential.ID, handle, string(encoded), name, rpID).Scan(&added.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("storing a passkey: %w", err)
	}
	return added, nil
}

func cleanPasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > passkeyNameMaxLength || strings.ContainsRune(name, 0) {
		return "", ErrPasskeyName
	}
	return name, nil
}

// RenamePasskey changes only the label, so it asks for no password.
func (s *Service) RenamePasskey(ctx context.Context, actor SecondFactorActor, id, name string) error {
	name, err := cleanPasskeyName(name)
	if err != nil {
		return err
	}
	passkeyID, err := uuid.Parse(id)
	if err != nil {
		return ErrPasskeyNotFound
	}
	return s.changeSecondFactors(ctx, actor, secondFactorChange{},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			tag, err := tx.Exec(ctx, `UPDATE auth_passkeys SET name = $3 WHERE id = $1 AND user_id = $2`, passkeyID, user.ID, name)
			if err != nil {
				return nil, nil, fmt.Errorf("renaming a passkey: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return nil, nil, ErrPasskeyNotFound
			}
			return nil, nil, nil
		})
}

// RemovePasskey deletes one of the account's passkeys.
func (s *Service) RemovePasskey(ctx context.Context, actor SecondFactorActor, id string) error {
	passkeyID, err := uuid.Parse(id)
	if err != nil {
		return ErrPasskeyNotFound
	}
	return s.changeSecondFactors(ctx, actor, secondFactorChange{checkPassword: true},
		func(tx pgx.Tx, user *models.User) (*auditmutation.Entry, error, error) {
			tag, err := tx.Exec(ctx, `DELETE FROM auth_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, user.ID)
			if err != nil {
				return nil, nil, fmt.Errorf("removing a passkey: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return nil, nil, ErrPasskeyNotFound
			}
			audit, err := recordSecondFactorAudit(ctx, tx, auditmutation.ActionPasskeyRemoved, user.ID,
				auditmutation.Removed(auditFieldPasskey, passkeyID.String()))
			return audit, nil, err
		})
}

// SecondFactorReset names the account to reset and who asks for it.
type SecondFactorReset struct {
	UserID int
	// IssuedBy is the administrator's account.
	IssuedBy int
	// ScopedKey marks a request authorized by a scoped API key.
	ScopedKey bool
}

// ResetSecondFactors is an administrator's way to let someone back in: it removes
// the account's authenticator, recovery codes and passkeys, and signs it out
// everywhere. The password stays. Removing a factor weakens the account as much
// as handing out a way in, so who may do it is CheckSignInLinkIssuer's rule. It asks
// for no password, so an administrator who isn't the Owner can't use it on their own
// account: an unattended session would then be enough to drop its second step.
func (s *Service) ResetSecondFactors(ctx context.Context, in SecondFactorReset) error {
	userID := in.UserID
	var audit *auditmutation.Entry
	err := pgx.BeginFunc(ctx, s.users.pool, func(tx pgx.Tx) error {
		target, actor, err := lockSignInLinkAccounts(ctx, tx, userID, in.IssuedBy)
		if err != nil {
			return err
		}
		if err := CheckSignInLinkIssuer(actor, target, in.ScopedKey); err != nil {
			return err
		}
		if actor.ID == target.ID && !actor.IsOwner {
			return ErrAdminProtected
		}
		if err := clearSecondFactorsTx(ctx, tx, userID); err != nil {
			return err
		}
		if err := RevokeSignInsInTransaction(ctx, tx, userID); err != nil {
			return err
		}
		audit, err = auditmutation.RecordMutation(ctx, tx, auditmutation.ActionSecondFactorsReset, auditmutation.TargetUser,
			strconv.Itoa(userID), http.StatusNoContent, auditmutation.SecretChanged("second_factors"))
		return err
	})
	if err != nil {
		return err
	}
	auditmutation.CommitMutation(ctx, audit)
	if s.sessionsRevoked != nil {
		s.sessionsRevoked(ctx, userID, "")
	}
	return nil
}

// clearSecondFactorsTx removes every factor of an account whose row the caller holds.
func clearSecondFactorsTx(ctx context.Context, tx pgx.Tx, userID int) error {
	for _, table := range []string{"auth_totp_factors", "auth_passkeys", "auth_second_factor_challenges"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("removing sign-in factors: %w", err)
		}
	}
	return nil
}
