-- +goose Up
-- +goose StatementBegin

-- An account's authenticator app (docs/architecture/second-factors.md).
-- Two-step sign-in is on for the account exactly when confirmed_at is set.
-- secret_ciphertext is encrypted with SECRET_KEY and bound to user_id.
-- Recovery codes live in the same row, as the SHA-256 of each unused one, so
-- a restore or a removal can never separate them from the app they stand in
-- for.
CREATE TABLE public.auth_totp_factors (
    user_id integer PRIMARY KEY REFERENCES public.users(id) ON DELETE CASCADE,
    secret_ciphertext text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    confirmed_at timestamptz,
    last_used_step bigint NOT NULL DEFAULT 0,
    wrong_codes integer NOT NULL DEFAULT 0 CHECK (wrong_codes >= 0),
    locked_until timestamptz,
    recovery_code_hashes bytea[] NOT NULL DEFAULT '{}'
);

-- Passkeys. credential is the WebAuthn library's public record of the
-- credential, with no private key in it. rp_id is the host the passkey was
-- made for; it only works while that is still the server's public host.
CREATE TABLE public.auth_passkeys (
    id uuid PRIMARY KEY,
    user_id integer NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    credential_id bytea NOT NULL UNIQUE,
    user_handle bytea NOT NULL,
    credential jsonb NOT NULL,
    name text NOT NULL,
    rp_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX auth_passkeys_user_id_idx ON public.auth_passkeys (user_id);

-- Sign-ins and passkey registrations waiting for their second request. The
-- token itself is never stored. user_id is null until a passkey names its
-- account.
CREATE TABLE public.auth_second_factor_challenges (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    purpose text NOT NULL CHECK (purpose IN ('second_step', 'passkey_sign_in', 'passkey_registration')),
    user_id integer REFERENCES public.users(id) ON DELETE CASCADE,
    password_digest bytea,
    webauthn_session jsonb,
    wrong_answers smallint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    CHECK (purpose = 'passkey_sign_in' OR (user_id IS NOT NULL AND password_digest IS NOT NULL))
);
CREATE INDEX auth_second_factor_challenges_expires_at_idx ON public.auth_second_factor_challenges (expires_at);
CREATE INDEX auth_second_factor_challenges_user_id_idx ON public.auth_second_factor_challenges (user_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS public.auth_second_factor_challenges;
DROP TABLE IF EXISTS public.auth_passkeys;
DROP TABLE IF EXISTS public.auth_totp_factors;
-- +goose StatementEnd
