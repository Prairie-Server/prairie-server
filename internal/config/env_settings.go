package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/prairie-server/prairie-server/internal/envutil"
)

// ReadSyncEnabled reads the startup flag separately from server settings so
// it cannot be persisted or surfaced as an administrator setting.
func ReadSyncEnabled(getenv func(string) string) (bool, error) {
	const name = "PRAIRIE_SYNC_ENABLED"
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return false, nil
	}
	return parseSettingBool(name, raw)
}

// EnvScope says where a setting set by an environment variable applies.
type EnvScope int

const (
	// EnvScopeStored settings are cluster-wide. An API server that starts with
	// the variable set validates the value, stores it in server_settings, and
	// refuses admin saves of the key. Every API server sharing a database
	// needs the same value, or the last one to start wins.
	EnvScopeStored EnvScope = iota
	// EnvScopeProcess settings apply to the process that reads them only. The
	// value is never stored: it overlays the loaded settings at startup and on
	// every reload, so replicas can differ.
	EnvScopeProcess
)

// EnvSettingVar maps one environment variable to the setting it sets.
type EnvSettingVar struct {
	Var   string
	Key   string
	Scope EnvScope
}

// BackupEnabledEnvVar sets backup.enabled and BackupBeforeUpgradeEnvVar
// backup.before_upgrade. A migration job reads these two alone, for the
// backup before migrations.
const (
	BackupEnabledEnvVar       = "PRAIRIE_BACKUP_ENABLED"
	BackupBeforeUpgradeEnvVar = "PRAIRIE_BACKUP_BEFORE_UPGRADE"
)

// envSettingVars is the one list of settings an operator can set from the
// environment. API servers (integrated and api mode) read it; proxies and
// transcode nodes do not. A key belongs here only when setting it needs
// nothing an admin save does beyond normalization, the cross-field checks,
// and the guards CheckEnvironmentSettings runs.
//
//nolint:goconst // The table spells each key out so it reads as the contract it is.
var envSettingVars = []EnvSettingVar{
	{"PRAIRIE_SERVER_NAME", "branding.server_name", EnvScopeStored},
	{"PRAIRIE_PUBLIC_URL", "server.public_url", EnvScopeStored},
	{"PRAIRIE_LOCAL_URL", ServerLocalURLSettingKey, EnvScopeStored},
	{"PRAIRIE_WEB_MEDIA_URL", WebMediaURLSettingKey, EnvScopeStored},
	{"PRAIRIE_LAN_DISCOVERY", ServerLANDiscoverySettingKey, EnvScopeStored},
	{"PRAIRIE_LOG_LEVEL", "server.log_level", EnvScopeStored},
	{"PRAIRIE_LOG_FORMAT", serverLogFormatSettingKey, EnvScopeStored},
	{"PRAIRIE_TRUSTED_PROXIES", "clientip.trusted_proxies", EnvScopeStored},
	{"PRAIRIE_SIGNUP_ENABLED", "signup.enabled", EnvScopeStored},

	{"PRAIRIE_JELLYFIN_ENABLED", "jellyfin_compat.enabled", EnvScopeStored},
	{"PRAIRIE_JELLYFIN_PUBLIC_URL", "jellyfin_compat.public_url", EnvScopeStored},
	{"PRAIRIE_JELLYFIN_SERVER_NAME", "jellyfin_compat.server_name", EnvScopeStored},
	{"PRAIRIE_AUDIOBOOKSHELF_ENABLED", "audiobookshelf_compat.enabled", EnvScopeStored},

	{"PRAIRIE_SEARCH_PROVIDER", "catalog.search.provider", EnvScopeStored},
	{"PRAIRIE_MEILISEARCH_URL", "catalog.search.meilisearch.url", EnvScopeStored},
	{"PRAIRIE_MEILISEARCH_API_KEY", "catalog.search.meilisearch.api_key", EnvScopeStored},
	{"PRAIRIE_MEILISEARCH_INDEX", "catalog.search.meilisearch.index", EnvScopeStored},

	{"PRAIRIE_ARTWORK_STORAGE", "artwork.storage_backend", EnvScopeStored},
	{"PRAIRIE_ARTWORK_PATH", "artwork.local_path", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_ENDPOINT", "s3.public_endpoint", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_READ_ENDPOINT", "s3.public_read_endpoint", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_REGION", "s3.public_region", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_BUCKET", "s3.public_bucket", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_KEY_PREFIX", "s3.public_key_prefix", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_PATH_STYLE", "s3.public_path_style", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_ACCESS_KEY", "s3.public_access_key", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_SECRET_KEY", "s3.public_secret_key", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_URL_AUTH", "s3.public_url_auth", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_TOKEN_SECRET", "s3.public_token_secret", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_TOKEN_PARAM", "s3.public_token_param", EnvScopeStored},
	{"PRAIRIE_S3_PUBLIC_TOKEN_TTL", "s3.public_token_ttl", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_ENDPOINT", "s3.private_endpoint", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_REGION", "s3.private_region", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_BUCKET", "s3.private_bucket", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_KEY_PREFIX", "s3.private_key_prefix", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_PATH_STYLE", "s3.private_path_style", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_ACCESS_KEY", "s3.private_access_key", EnvScopeStored},
	{"PRAIRIE_S3_PRIVATE_SECRET_KEY", "s3.private_secret_key", EnvScopeStored},

	{"PRAIRIE_SMTP_ENABLED", "email.enabled", EnvScopeStored},
	{"PRAIRIE_SMTP_HOST", "email.smtp_host", EnvScopeStored},
	{"PRAIRIE_SMTP_PORT", "email.smtp_port", EnvScopeStored},
	{"PRAIRIE_SMTP_SECURITY", "email.smtp_security", EnvScopeStored},
	{"PRAIRIE_SMTP_USER", "email.smtp_username", EnvScopeStored},
	{"PRAIRIE_SMTP_PASSWORD", "email.smtp_password", EnvScopeStored},
	{"PRAIRIE_SMTP_FROM_ADDRESS", "email.from_address", EnvScopeStored},
	{"PRAIRIE_SMTP_FROM_NAME", "email.from_name", EnvScopeStored},

	{"PRAIRIE_DISCORD_CLIENT_ID", "discord.client_id", EnvScopeStored},
	{"PRAIRIE_DISCORD_CLIENT_SECRET", "discord.client_secret", EnvScopeStored},
	{"PRAIRIE_DISCORD_BOT_TOKEN", "discord.bot_token", EnvScopeStored},

	{"PRAIRIE_FFMPEG_PATH", "playback.ffmpeg_path", EnvScopeStored},
	{"PRAIRIE_HW_ACCEL", "playback.hw_accel", EnvScopeStored},
	{"PRAIRIE_HW_DEVICE", "playback.hw_device", EnvScopeStored},
	{"PRAIRIE_TRANSCODE_DIR", playbackTranscodeDirSettingKey, EnvScopeStored},
	{"PRAIRIE_TRANSCODE_ENABLED", "playback.transcode_enabled", EnvScopeStored},
	{"PRAIRIE_DOWNLOAD_ARTIFACT_DIR", downloadArtifactDirSettingKey, EnvScopeStored},
	{"PRAIRIE_DOWNLOAD_ARTIFACT_MAX_BYTES", "download.artifact_max_bytes", EnvScopeStored},

	{"PRAIRIE_SCANNER_REALTIME_MONITORING", "scanner.realtime_monitoring", EnvScopeStored},

	{BackupEnabledEnvVar, BackupEnabledSettingKey, EnvScopeStored},
	{BackupBeforeUpgradeEnvVar, BackupBeforeUpgradeSettingKey, EnvScopeStored},
	{"PRAIRIE_BACKUP_TIME", BackupTimeSettingKey, EnvScopeStored},
	{"PRAIRIE_BACKUP_KEEP", BackupKeepSettingKey, EnvScopeStored},
	{"PRAIRIE_BACKUP_INCLUDE_SUBTITLES", BackupIncludeSubtitlesSettingKey, EnvScopeStored},
	{"PRAIRIE_BACKUP_INCLUDE_INTRO_FINGERPRINTS", BackupIncludeIntroFingerprintsSettingKey, EnvScopeStored},

	{"PRAIRIE_RECOMMENDATIONS_ENABLED", "recommendations.enabled", EnvScopeStored},
	{"PRAIRIE_RECOMMENDATIONS_PROVIDER", EmbeddingProviderSettingKey, EnvScopeStored},
	{"PRAIRIE_RECOMMENDATIONS_MODEL", "recommendations.embedding_model", EnvScopeStored},

	{"PRAIRIE_TMDB_API_KEY", "tmdb.api_key", EnvScopeStored},
	{"PRAIRIE_MDBLIST_API_KEY", "mdblist.api_key", EnvScopeStored},

	{"PRAIRIE_DB_MAX_CONNECTIONS", "database.max_connections", EnvScopeProcess},
	{"PRAIRIE_USERDB_POOL_MAX_OPEN", "userdb.pool_max_open", EnvScopeProcess},
	{"PRAIRIE_SCANNER_WORKERS", "scanner.workers", EnvScopeProcess},
	{"PRAIRIE_MATCHER_WORKERS", "matcher.workers", EnvScopeProcess},
}

// EnvSetting is one value the environment sets.
type EnvSetting struct {
	EnvSettingVar
	Value string
}

// EnvSettings are the values the environment sets, normalized per key.
type EnvSettings []EnvSetting

// ReadEnvSettings returns the settings the environment sets. A blank or unset
// variable sets nothing. A setting whose key is in secretKeys (the settings
// stored encrypted) can instead be read from the file its _FILE variant
// names; the setting then records that variable as the one that sets it.
// Each value is normalized the way an admin save normalizes it, and an
// invalid value is an error naming the variable.
func ReadEnvSettings(getenv func(string) string, secretKeys map[string]bool) (EnvSettings, error) {
	var out EnvSettings
	for _, v := range envSettingVars {
		var raw string
		fromFile := false
		if secretKeys[v.Key] {
			var (
				usedVar string
				err     error
			)
			if raw, usedVar, err = envutil.LookupSecret(getenv, v.Var); err != nil {
				return nil, err
			}
			fromFile = usedVar != v.Var
			v.Var = usedVar
		} else {
			raw = getenv(v.Var)
		}
		// Direct values trim whitespace and treat blank as unset. Values from
		// _FILE already passed LookupSecret's blank check and keep everything
		// past the single removed line ending intact.
		if !fromFile {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
		}
		normalized, err := NormalizeAdminSetting(v.Key, raw)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", v.Var, err)
		}
		out = append(out, EnvSetting{EnvSettingVar: v, Value: normalized})
	}
	return out, nil
}

// Values returns the values of the given scope keyed by setting.
func (s EnvSettings) Values(scope EnvScope) map[string]string {
	out := map[string]string{}
	for _, setting := range s {
		if setting.Scope == scope {
			out[setting.Key] = setting.Value
		}
	}
	return out
}

// All returns every value keyed by setting.
func (s EnvSettings) All() map[string]string {
	out := make(map[string]string, len(s))
	for _, setting := range s {
		out[setting.Key] = setting.Value
	}
	return out
}

// Vars returns the variable that sets each key.
func (s EnvSettings) Vars() map[string]string {
	out := make(map[string]string, len(s))
	for _, setting := range s {
		out[setting.Key] = setting.Var
	}
	return out
}

// VarsFor returns the sorted variables that set any of keys, or every
// variable when keys is nil.
func (s EnvSettings) VarsFor(keys map[string]bool) []string {
	var out []string
	for _, setting := range s {
		if keys == nil || keys[setting.Key] {
			out = append(out, setting.Var)
		}
	}
	sort.Strings(out)
	return out
}
