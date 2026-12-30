package buildinfo

import (
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
)

const unavailableDisplay = "unavailable"

// Update status values returned on GET /admin/system/build.
const (
	UpdateStatusUpToDate        = "up_to_date"
	UpdateStatusUpdateAvailable = "update_available"
	UpdateStatusUnknown         = "unknown"
)

var (
	revisionOverride string
	dirtyOverride    string
	versionOverride  string
	// buildNumberOverride and builtAtOverride carry the CI container identity
	// (upstream's BUILD_NUMBER / BUILD_DATE ldflags). Both are optional.
	buildNumberOverride string
	builtAtOverride     string
)

// versionFile holds the release version of a published release image. The
// release workflow adds it as a layer on top of the image CI already built and
// tested, so the binary itself never changes between a build and its release.
// Builds outside Docker can set versionOverride with -ldflags instead.
const versionFile = "/usr/share/prairie/version"

// releaseVersion matches a release tag without its leading v: 0.24.0,
// 1.0.0-beta.1 or 1.0.0-rc.1. Anything else in the file or the ldflag is ignored.
var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(beta|rc)\.[1-9][0-9]*)?$`)

// Info describes the running Prairie build from Go VCS metadata and CI-injected
// container identity, plus optional marketing-version / update-channel fields.
// Display is the release version when the build has one (the release image's
// version file or the versionOverride build flag) and the short revision
// otherwise.
type Info struct {
	Display   string `json:"display"`
	Revision  string `json:"revision"`
	Dirty     bool   `json:"dirty"`
	VCSTime   string `json:"vcs_time"`
	Available bool   `json:"available"`

	// BuildNumber and BuiltAt identify the CI-built container, when stamped.
	BuildNumber uint64 `json:"build_number"`
	BuiltAt     string `json:"built_at"`

	// Version is the stamped marketing semver when the binary was built from
	// a release tag (BUILD_VERSION / versionOverride). Empty for plain SHA
	// builds.
	Version string `json:"version,omitempty"`
	// LatestVersion is the newest GitHub release tag discovered by the
	// update check, when available.
	LatestVersion string `json:"latest_version,omitempty"`
	// UpdateStatus is up_to_date, update_available, or unknown.
	UpdateStatus string `json:"update_status,omitempty"`
	// ChangelogURL points at release notes (specific tag page or /releases).
	ChangelogURL string `json:"changelog_url,omitempty"`
	// ReleaseURL is the latest GitHub release HTML page when known.
	ReleaseURL string `json:"release_url,omitempty"`
}

// Current reads build metadata from the running binary.
func Current() Info {
	overrideRevision, overrideDirty := parseOverrides(revisionOverride, dirtyOverride)
	v := version()

	var current Info
	if info, ok := debug.ReadBuildInfo(); ok {
		current = resolve(info.Settings, overrideRevision, overrideDirty, v)
	} else {
		current = buildInfo(overrideRevision, overrideDirty, "", v)
	}
	current.BuildNumber = parseBuildNumber(buildNumberOverride)
	current.BuiltAt = strings.TrimSpace(builtAtOverride)
	return withVersion(current, v)
}

func parseBuildNumber(value string) uint64 {
	buildNumber, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return buildNumber
}

// version is read once: the file belongs to the image and cannot change while
// the process runs.
var version = sync.OnceValue(func() string { return readVersion(versionOverride, versionFile) })

func readVersion(override, path string) string {
	if v := strings.TrimSpace(override); v != "" {
		return validVersion(normalizeVersion(v))
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: versionFile in production, a temp file in tests
	if err != nil {
		return ""
	}
	return validVersion(normalizeVersion(string(data)))
}

func validVersion(v string) string {
	if !releaseVersion.MatchString(v) {
		return ""
	}
	return v
}

// withVersion names a release build by its version, keeping the revision in
// Revision and a dirty tree visible in Display.
func withVersion(info Info, version string) Info {
	if version == "" || !info.Available {
		return info
	}
	info.Display = version
	if info.Dirty {
		info.Display += "+dirty"
	}
	return info
}

// UserAgent names this Prairie build for third-party APIs that ask callers to
// identify their application and version, for example "Prairie/ce6a0f53". A build
// without revision metadata reports "Prairie/dev".
func UserAgent() string { return userAgent() }

var userAgent = sync.OnceValue(func() string { return userAgentFor(Current()) })

// userAgentFor keeps only HTTP token characters of the build's display name,
// so a revision injected at build time can never make the header invalid
// and fail every request that carries it.
func userAgentFor(info Info) string {
	version := ""
	if info.Available {
		version = strings.Map(func(r rune) rune {
			if r < 0x80 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
				return r
			}
			return -1
		}, info.Display)
	}
	if version == "" {
		version = "dev"
	}
	return "Prairie/" + version
}

func resolve(settings []debug.BuildSetting, fallbackRevision string, fallbackDirty bool, version string) Info {
	var (
		revision string
		vcsTime  string
		dirty    bool
	)

	for _, setting := range settings {
		switch setting.Key {
		case "vcs.revision":
			revision = strings.TrimSpace(setting.Value)
		case "vcs.time":
			vcsTime = strings.TrimSpace(setting.Value)
		case "vcs.modified":
			dirty = strings.EqualFold(strings.TrimSpace(setting.Value), "true")
		}
	}

	if revision != "" {
		return buildInfo(revision, dirty, vcsTime, version)
	}

	return buildInfo(fallbackRevision, fallbackDirty, "", version)
}

func parseOverrides(revision, dirty string) (string, bool) {
	return strings.TrimSpace(revision), strings.EqualFold(strings.TrimSpace(dirty), "true")
}

func buildInfo(revision string, dirty bool, vcsTime string, version string) Info {
	revision = strings.TrimSpace(revision)
	vcsTime = strings.TrimSpace(vcsTime)
	version = normalizeVersion(version)
	if revision == "" {
		info := unavailableInfo()
		info.Version = version
		return info
	}

	display := revision
	if len(display) > 8 {
		display = display[:8]
	}
	if dirty {
		display += "+dirty"
	}
	// Prefer the marketing version in the short display when stamped.
	if version != "" {
		display = version
		if dirty {
			display += "+dirty"
		}
	}

	return Info{
		Display:   display,
		Revision:  revision,
		Dirty:     dirty,
		VCSTime:   vcsTime,
		Available: true,
		Version:   version,
	}
}

func unavailableInfo() Info {
	return Info{
		Display:   unavailableDisplay,
		Revision:  "",
		Dirty:     false,
		VCSTime:   "",
		Available: false,
	}
}

func normalizeVersion(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(text), "v") && len(text) > 1 {
		if text[1] >= '0' && text[1] <= '9' {
			return strings.TrimSpace(text[1:])
		}
	}
	return text
}
