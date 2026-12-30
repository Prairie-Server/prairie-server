-- +goose Up
-- +goose StatementBegin
-- The server derives prairie-app-<key UUID> from the live session, but the
-- grant download checks matched only the silo-app- prefix. Revoking an
-- installation therefore left its downloads and monitors running. Match both:
-- a database that came from Silo can still hold silo-app- rows.
--
-- Wait for revocations in progress, which take the key before its downloads,
-- so that each one is seen by either the new trigger or the cleanup below.
-- A running server locks downloads and monitors in either order, so a try that
-- waits too long releases every lock it took and starts again.
-- PostgreSQL cancels an autovacuum only for a lock that has waited out
-- deadlock_timeout (1s by default), so take downloads, the largest table,
-- first and wait longer for it, while holding nothing else.
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
    old_timeout text := current_setting('lock_timeout');
BEGIN
    LOOP
        BEGIN
            PERFORM set_config('lock_timeout', '1500ms', true);
            LOCK TABLE public.downloads IN ACCESS EXCLUSIVE MODE;
            PERFORM set_config('lock_timeout', '200ms', true);
            LOCK TABLE public.auth_device_keys IN SHARE ROW EXCLUSIVE MODE;
            LOCK TABLE public.download_subscriptions IN ACCESS EXCLUSIVE MODE;
            EXIT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            IF clock_timestamp() >= deadline THEN
                RAISE;
            END IF;
        END;
        PERFORM pg_sleep(0.1);
    END LOOP;
    PERFORM set_config('lock_timeout', old_timeout, true);
END
$$;

-- The key ID of a reserved installation ID, or NULL for an ordinary device.
CREATE FUNCTION public.download_app_key_id(installation text) RETURNS uuid
LANGUAGE sql IMMUTABLE AS $$
    SELECT substring(installation FROM '^(?:prairie|silo)-app-(.*)$')::uuid
$$;

-- Take the users FK lock before the key, as account changes do. Keep
-- the key locked through the write so revocation sees the committed rows.
CREATE OR REPLACE FUNCTION public.lock_download_app_key(account_id integer, installation text)
RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
    app_key uuid := public.download_app_key_id(installation);
BEGIN
    IF app_key IS NULL THEN
        RETURN true;
    END IF;
    PERFORM 1 FROM public.users WHERE id = account_id FOR KEY SHARE;
    PERFORM 1 FROM public.auth_device_keys
        WHERE id = app_key AND user_id = account_id
          AND enrolled_via = 'grant' AND status = 'active' AND revoked_at IS NULL
        FOR SHARE;
    RETURN FOUND;
END
$$;

CREATE OR REPLACE FUNCTION public.check_download_app_key() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF public.lock_download_app_key(NEW.user_id, NEW.device_id) THEN
            RETURN NEW;
        END IF;
    ELSE
        -- PostgreSQL has locked the monitor by this point. Writers take
        -- the key first, including upserts through their INSERT trigger.
        -- A writer from an older server must never wait here on a revoker
        -- that may already be waiting for this monitor.
        PERFORM 1 FROM public.auth_device_keys
            WHERE id = public.download_app_key_id(NEW.device_id) AND user_id = NEW.user_id
              AND enrolled_via = 'grant' AND status = 'active' AND revoked_at IS NULL
            FOR SHARE NOWAIT;
        IF FOUND THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'Download installation is no longer active' USING ERRCODE = '23514';
END
$$;

DROP TRIGGER downloads_check_app_key ON public.downloads;
CREATE TRIGGER downloads_check_app_key
    BEFORE INSERT ON public.downloads FOR EACH ROW
    WHEN (NEW.device_id LIKE 'prairie-app-%' OR NEW.device_id LIKE 'silo-app-%')
    EXECUTE FUNCTION public.check_download_app_key();

DROP TRIGGER subscriptions_check_app_key ON public.download_subscriptions;
CREATE TRIGGER subscriptions_check_app_key
    BEFORE INSERT OR UPDATE OF active ON public.download_subscriptions FOR EACH ROW
    WHEN (NEW.active AND (NEW.device_id LIKE 'prairie-app-%' OR NEW.device_id LIKE 'silo-app-%'))
    EXECUTE FUNCTION public.check_download_app_key();

CREATE OR REPLACE FUNCTION public.revoke_app_downloads() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    installations text[] := ARRAY['prairie-app-' || NEW.id::text, 'silo-app-' || NEW.id::text];
BEGIN
    UPDATE public.downloads
        SET status = 'revoked', revoked_at = NEW.revoked_at,
            revoked_reason = 'app_key_revoked', updated_at = now()
        WHERE user_id = NEW.user_id AND device_id = ANY (installations) AND status <> 'revoked';
    UPDATE public.download_subscriptions
        SET active = false, updated_at = now()
        WHERE user_id = NEW.user_id AND device_id = ANY (installations) AND active;
    RETURN NEW;
END
$$;

-- Withdraw what earlier revocations missed.
UPDATE public.downloads d
    SET status = 'revoked', revoked_at = k.revoked_at,
        revoked_reason = 'app_key_revoked', updated_at = now()
    FROM public.auth_device_keys k
    WHERE k.enrolled_via = 'grant' AND k.revoked_at IS NOT NULL AND d.user_id = k.user_id
      AND d.device_id IN ('prairie-app-' || k.id::text, 'silo-app-' || k.id::text)
      AND d.status <> 'revoked';
UPDATE public.download_subscriptions s
    SET active = false, updated_at = now()
    FROM public.auth_device_keys k
    WHERE k.enrolled_via = 'grant' AND k.revoked_at IS NOT NULL AND s.user_id = k.user_id
      AND s.device_id IN ('prairie-app-' || k.id::text, 'silo-app-' || k.id::text)
      AND s.active;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- Restore the silo-app- checks. Withdrawn downloads stay withdrawn, because
-- their keys are still revoked.
-- Take the locks as the Up does.
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
    old_timeout text := current_setting('lock_timeout');
BEGIN
    LOOP
        BEGIN
            PERFORM set_config('lock_timeout', '1500ms', true);
            LOCK TABLE public.downloads IN ACCESS EXCLUSIVE MODE;
            PERFORM set_config('lock_timeout', '200ms', true);
            LOCK TABLE public.auth_device_keys IN SHARE ROW EXCLUSIVE MODE;
            LOCK TABLE public.download_subscriptions IN ACCESS EXCLUSIVE MODE;
            EXIT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            IF clock_timestamp() >= deadline THEN
                RAISE;
            END IF;
        END;
        PERFORM pg_sleep(0.1);
    END LOOP;
    PERFORM set_config('lock_timeout', old_timeout, true);
END
$$;

CREATE OR REPLACE FUNCTION public.revoke_app_downloads() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    installation text := 'silo-app-' || NEW.id::text;
BEGIN
    UPDATE public.downloads
        SET status = 'revoked', revoked_at = NEW.revoked_at,
            revoked_reason = 'app_key_revoked', updated_at = now()
        WHERE user_id = NEW.user_id AND device_id = installation AND status <> 'revoked';
    UPDATE public.download_subscriptions
        SET active = false, updated_at = now()
        WHERE user_id = NEW.user_id AND device_id = installation AND active;
    RETURN NEW;
END
$$;

DROP TRIGGER subscriptions_check_app_key ON public.download_subscriptions;
CREATE TRIGGER subscriptions_check_app_key
    BEFORE INSERT OR UPDATE OF active ON public.download_subscriptions FOR EACH ROW
    WHEN (NEW.active AND NEW.device_id LIKE 'silo-app-%')
    EXECUTE FUNCTION public.check_download_app_key();

DROP TRIGGER downloads_check_app_key ON public.downloads;
CREATE TRIGGER downloads_check_app_key
    BEFORE INSERT ON public.downloads FOR EACH ROW
    WHEN (NEW.device_id LIKE 'silo-app-%')
    EXECUTE FUNCTION public.check_download_app_key();

CREATE OR REPLACE FUNCTION public.check_download_app_key() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF public.lock_download_app_key(NEW.user_id, NEW.device_id) THEN
            RETURN NEW;
        END IF;
    ELSE
        -- PostgreSQL has locked the monitor by this point. Writers take
        -- the key first, including upserts through their INSERT trigger.
        -- A writer from an older server must never wait here on a revoker
        -- that may already be waiting for this monitor.
        PERFORM 1 FROM public.auth_device_keys
            WHERE id = substring(NEW.device_id FROM 10)::uuid AND user_id = NEW.user_id
              AND enrolled_via = 'grant' AND status = 'active' AND revoked_at IS NULL
            FOR SHARE NOWAIT;
        IF FOUND THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'Download installation is no longer active' USING ERRCODE = '23514';
END
$$;

CREATE OR REPLACE FUNCTION public.lock_download_app_key(account_id integer, installation text)
RETURNS boolean LANGUAGE plpgsql AS $$
BEGIN
    IF installation NOT LIKE 'silo-app-%' THEN
        RETURN true;
    END IF;
    PERFORM 1 FROM public.users WHERE id = account_id FOR KEY SHARE;
    PERFORM 1 FROM public.auth_device_keys
        WHERE id = substring(installation FROM 10)::uuid AND user_id = account_id
          AND enrolled_via = 'grant' AND status = 'active' AND revoked_at IS NULL
        FOR SHARE;
    RETURN FOUND;
END
$$;

DROP FUNCTION public.download_app_key_id(text);
-- +goose StatementEnd
