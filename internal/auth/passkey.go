package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"

	"github.com/prairie-server/prairie-server/internal/config"
	"github.com/prairie-server/prairie-server/internal/models"
)

var (
	// ErrPasskeysUnavailable means the server's public URL can't carry
	// passkeys: they need https (or http on localhost) and a host name.
	ErrPasskeysUnavailable = errors.New("passkeys need an https public URL with a host name")
	ErrPasskeyInvalid      = errors.New("the passkey was not accepted")
)

const (
	defaultServerName    = "Prairie"
	serverNameSettingKey = "branding.server_name"
)

// relyingParty is who a passkey is made for. A passkey only works for the host
// name it was made on.
type relyingParty struct {
	id     string
	origin string
	name   string
}

func readRelyingParty(ctx context.Context, db rowQuerier) (*relyingParty, error) {
	publicURL, err := readServerSetting(ctx, db, config.ServerPublicURLSettingKey)
	if err != nil {
		return nil, fmt.Errorf("reading the public URL: %w", err)
	}
	party, ok := relyingPartyForURL(publicURL)
	if !ok {
		return nil, ErrPasskeysUnavailable
	}
	if party.name, err = readServerName(ctx, db); err != nil {
		return nil, err
	}
	return party, nil
}

func readServerName(ctx context.Context, db rowQuerier) (string, error) {
	name, err := readServerSetting(ctx, db, serverNameSettingKey)
	if err != nil {
		return "", fmt.Errorf("reading the server name: %w", err)
	}
	if name = strings.TrimSpace(name); name == "" {
		name = defaultServerName
	}
	return name, nil
}

func relyingPartyForURL(publicURL string) (*relyingParty, bool) {
	parsed, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil {
		return nil, false
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" || net.ParseIP(host) != nil {
		return nil, false
	}
	if scheme != "https" && (scheme != "http" || host != "localhost") {
		return nil, false
	}
	origin := scheme + "://" + host
	// Browsers leave a scheme's own port out of the origin.
	if port := parsed.Port(); port != "" && (scheme != "https" || port != "443") && (scheme != "http" || port != "80") {
		origin += ":" + port
	}
	return &relyingParty{id: host, origin: origin}, true
}

func (p *relyingParty) webAuthn() (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{
		Enforce: true, Timeout: secondFactorChallengeTTL, TimeoutUVD: secondFactorChallengeTTL,
	}
	required := true
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  p.id,
		RPDisplayName:         p.name,
		RPOrigins:             []string{p.origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: &required,
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
		// Password managers may report extension results nobody asked for. The
		// server reads none of them, so they are no reason to refuse a passkey.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
	})
	if err != nil {
		return nil, fmt.Errorf("configuring passkeys for %s: %w", p.id, err)
	}
	return wa, nil
}

// passkeyUser is an account as the WebAuthn library sees it. The handle is
// random, so an authenticator never learns the account id.
type passkeyUser struct {
	user        *models.User
	handle      []byte
	credentials webauthn.Credentials
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u *passkeyUser) WebAuthnName() string                       { return u.user.Username }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.user.Username }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// loadPasskeyUser reads the account's passkeys for one relying party. They share
// a handle; with none yet, the handle is empty.
func loadPasskeyUser(ctx context.Context, tx pgx.Tx, user *models.User, rpID string) (*passkeyUser, error) {
	rows, err := tx.Query(ctx, `SELECT user_handle, credential FROM auth_passkeys
		WHERE user_id = $1 AND rp_id = $2 ORDER BY created_at, id`, user.ID, rpID)
	if err != nil {
		return nil, fmt.Errorf("reading passkeys: %w", err)
	}
	defer rows.Close()
	loaded := &passkeyUser{user: user}
	for rows.Next() {
		var raw []byte
		var credential webauthn.Credential
		if err := rows.Scan(&loaded.handle, &raw); err != nil {
			return nil, fmt.Errorf("reading a passkey: %w", err)
		}
		if err := json.Unmarshal(raw, &credential); err != nil {
			return nil, fmt.Errorf("decoding a passkey: %w", err)
		}
		loaded.credentials = append(loaded.credentials, credential)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading passkeys: %w", err)
	}
	return loaded, nil
}

// SecondStepPasskeyOptions starts a passkey answer to a second step. The
// WebAuthn session is kept on the challenge, and a new call replaces it.
func (s *Service) SecondStepPasskeyOptions(ctx context.Context, token string) (*protocol.CredentialAssertion, error) {
	tokenHash, err := challengeTokenHash(token)
	if err != nil {
		return nil, err
	}
	var options *protocol.CredentialAssertion
	err = pgx.BeginFunc(ctx, s.users.pool, func(tx pgx.Tx) error {
		challenge, err := lockUserChallenge(ctx, tx, tokenHash, challengeSecondStep)
		if err != nil {
			return err
		}
		party, err := readRelyingParty(ctx, tx)
		if err != nil {
			return err
		}
		wa, err := party.webAuthn()
		if err != nil {
			return err
		}
		// The name isn't part of an assertion, so the account row isn't read.
		user, err := loadPasskeyUser(ctx, tx, &models.User{ID: challenge.userID}, party.id)
		if err != nil {
			return err
		}
		if len(user.credentials) == 0 {
			return ErrPasskeyInvalid
		}
		var session *webauthn.SessionData
		options, session, err = wa.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			return fmt.Errorf("starting the passkey step: %w", err)
		}
		encoded, err := encodeWebAuthnSession(session)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_second_factor_challenges
			SET webauthn_session = $2::jsonb WHERE token_hash = $1`, tokenHash, encoded); err != nil {
			return fmt.Errorf("storing the passkey session: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return options, nil
}

func (s *Service) checkSecondStepPasskey(ctx context.Context, tx pgx.Tx, user *models.User, challenge *secondFactorChallenge, response []byte) (refusal, err error) {
	if challenge.session == nil {
		return ErrPasskeyInvalid, nil
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return ErrPasskeyInvalid, nil
	}
	party, err := readRelyingParty(ctx, tx)
	if errors.Is(err, ErrPasskeysUnavailable) {
		return ErrPasskeyInvalid, nil
	}
	if err != nil {
		return nil, err
	}
	wa, err := party.webAuthn()
	if err != nil {
		return nil, err
	}
	loaded, err := loadPasskeyUser(ctx, tx, user, party.id)
	if err != nil {
		return nil, err
	}
	credential, err := wa.ValidateLogin(loaded, *challenge.session, parsed)
	if err != nil {
		return ErrPasskeyInvalid, nil
	}
	return recordPasskeyUse(ctx, tx, user.ID, credential)
}

// recordPasskeyUse refuses a passkey whose signature counter went backwards,
// the sign of a copied security key.
func recordPasskeyUse(ctx context.Context, tx pgx.Tx, userID int, credential *webauthn.Credential) (refusal, err error) {
	if credential.Authenticator.CloneWarning {
		return ErrPasskeyInvalid, nil
	}
	encoded, _ := json.Marshal(credential) // Plain data, which always encodes.
	tag, err := tx.Exec(ctx, `UPDATE auth_passkeys SET credential = $3::jsonb, last_used_at = NOW()
		WHERE user_id = $1 AND credential_id = $2`, userID, credential.ID, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("recording passkey use: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrPasskeyInvalid, nil
	}
	return nil, nil
}

// PasskeySignInOptions starts a sign-in with a passkey alone.
type PasskeySignInOptions struct {
	Challenge string
	ExpiresAt time.Time
	Options   *protocol.CredentialAssertion
}

func (s *Service) BeginPasskeySignIn(ctx context.Context) (*PasskeySignInOptions, error) {
	party, err := readRelyingParty(ctx, s.users.pool)
	if err != nil {
		return nil, err
	}
	wa, err := party.webAuthn()
	if err != nil {
		return nil, err
	}
	options, session, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, fmt.Errorf("starting a passkey sign-in: %w", err)
	}
	token, expiresAt, err := insertSecondFactorChallenge(ctx, s.users.pool, challengePasskeySignIn, nil, session)
	if err != nil {
		return nil, err
	}
	return &PasskeySignInOptions{Challenge: token, ExpiresAt: expiresAt, Options: options}, nil
}

// PasskeySignIn is a passkey response to BeginPasskeySignIn.
type PasskeySignIn struct {
	Challenge  string
	Response   []byte
	DeviceName string
	IP         string
}

// SignInWithPasskey signs in to a local account. The passkey verified its
// owner, so it stands for both steps. Every refusal before the passkey is
// proven is ErrPasskeyInvalid, which says nothing about the account.
func (s *Service) SignInWithPasskey(ctx context.Context, in PasskeySignIn) (*TokenPair, *models.User, error) {
	waSession, err := s.takePasskeySignIn(ctx, in.Challenge)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Response)
	if err != nil {
		return nil, nil, ErrPasskeyInvalid
	}
	party, err := readRelyingParty(ctx, s.users.pool)
	if err != nil {
		return nil, nil, err
	}
	wa, err := party.webAuthn()
	if err != nil {
		return nil, nil, err
	}
	var userID int
	err = s.users.pool.QueryRow(ctx, `SELECT user_id FROM auth_passkeys WHERE credential_id = $1 AND rp_id = $2`,
		parsed.RawID, party.id).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrPasskeyInvalid
	}
	if err != nil {
		return nil, nil, fmt.Errorf("looking up a passkey: %w", err)
	}

	var user *models.User
	session := s.newPasswordSession(in.DeviceName, in.IP)
	err = pgx.BeginFunc(ctx, s.users.pool, func(tx pgx.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if IsNotFound(err) {
			return ErrPasskeyInvalid
		}
		if err != nil {
			return err
		}
		loaded, err := loadPasskeyUser(ctx, tx, current, party.id)
		if err != nil {
			return err
		}
		_, credential, err := wa.ValidatePasskeyLogin(func(_, handle []byte) (webauthn.User, error) {
			if len(handle) == 0 || !bytes.Equal(handle, loaded.handle) {
				return nil, ErrPasskeyInvalid
			}
			return loaded, nil
		}, *waSession, parsed)
		if err != nil {
			return ErrPasskeyInvalid
		}
		refusal, err := recordPasskeyUse(ctx, tx, current.ID, credential)
		if err != nil {
			return err
		}
		if refusal != nil {
			return refusal
		}
		if err := localSignInAllowed(ctx, tx, current); err != nil {
			return err
		}
		user = current
		session.UserID = current.ID
		return s.sessions.createWithQuerier(ctx, tx, session)
	})
	if err != nil {
		return nil, nil, err
	}
	return s.finishLocalSignIn(ctx, user, session)
}

// takePasskeySignIn spends the challenge whatever comes of the attempt.
func (s *Service) takePasskeySignIn(ctx context.Context, token string) (*webauthn.SessionData, error) {
	tokenHash, err := challengeTokenHash(token)
	if err != nil {
		return nil, err
	}
	var raw []byte
	err = s.users.pool.QueryRow(ctx, `DELETE FROM auth_second_factor_challenges
		WHERE token_hash = $1 AND purpose = $2 AND expires_at > clock_timestamp()
		RETURNING webauthn_session`, tokenHash, challengePasskeySignIn).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSecondFactorChallengeInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("taking a passkey challenge: %w", err)
	}
	session := &webauthn.SessionData{}
	if err := json.Unmarshal(raw, session); err != nil {
		return nil, fmt.Errorf("decoding passkey session: %w", err)
	}
	return session, nil
}
