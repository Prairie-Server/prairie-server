// Package guideprovider lets a guide source be a Schedules Direct or a
// Gracenote lineup. Such a source is stored as any other: an https address at
// the provider, sealed with its headers. Reader recognises that address,
// downloads the lineup through the provider's own API and hands the importer
// an XMLTV document.
package guideprovider

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

// The headers of a Schedules Direct source. They sign the provider's API in
// and are never sent as HTTP headers.
const (
	HeaderUsername = "Username"
	// HeaderPasswordSHA1 is the hash the provider takes in place of the
	// password. HeaderPassword is the password itself, for a source typed in
	// by hand.
	HeaderPasswordSHA1 = "Password-Sha1"
	HeaderPassword     = "Password"
)

const (
	defaultDays = 7
	lineupsPath = "/lineups/"
	gridPath    = "/api/grid"
)

// maxDays is as far ahead as the guide keeps programs.
const maxDays = int(livetv.GuideFuture / (24 * time.Hour))

// lineup is what a source's config asks a provider for. One of the two
// providers' fields is set.
type lineup struct {
	schedulesDirect *schedulesDirectLineup
	gracenote       *gracenote.GridParams
	days            int
}

type schedulesDirectLineup struct {
	username, passwordSHA1, id string
}

var errIncomplete = errors.New("the guide source is missing its lineup or sign-in")

// SchedulesDirectConfig is the config of a guide source that reads a Schedules
// Direct lineup, days ahead.
func SchedulesDirectConfig(username, passwordSHA1, lineupID string, days int) livetv.GuideSourceConfig {
	address := schedulesdirect.DefaultBaseURL + lineupsPath + url.PathEscape(lineupID) + "?days=" + strconv.Itoa(boundedDays(days))
	return livetv.GuideSourceConfig{
		Location: livetv.Location{URL: livetv.NewSecret(address)},
		Headers: map[string]livetv.Secret{
			HeaderUsername:     livetv.NewSecret(username),
			HeaderPasswordSHA1: livetv.NewSecret(passwordSHA1),
		},
	}
}

// GracenoteConfig is the config of a guide source that reads a Gracenote
// lineup, days ahead.
func GracenoteConfig(params gracenote.GridParams, days int) livetv.GuideSourceConfig {
	query := url.Values{"days": {strconv.Itoa(boundedDays(days))}}
	for name, value := range map[string]string{
		"country": params.Country, "postalCode": params.PostalCode, "lineupId": params.LineupID,
		"headendId": params.HeadendID, "device": params.Device, "pref": params.Pref,
	} {
		if value != "" {
			query.Set(name, value)
		}
	}
	return livetv.GuideSourceConfig{Location: livetv.Location{URL: livetv.NewSecret(gracenote.DefaultBaseURL + gridPath + "?" + query.Encode())}}
}

// parse returns the lineup a config asks for, or nil when the config is an
// ordinary XMLTV address or file.
func parse(cfg livetv.GuideSourceConfig) (*lineup, error) {
	address, err := url.Parse(cfg.Location.URL.Reveal())
	if err != nil {
		return nil, nil //nolint:nilerr // Not a provider's address; the next reader reports it.
	}
	query := address.Query()
	days, _ := strconv.Atoi(query.Get("days"))
	out := &lineup{days: boundedDays(days)}

	if escaped, ok := strings.CutPrefix(address.EscapedPath(), pathOf(schedulesdirect.DefaultBaseURL)+lineupsPath); ok && at(address, schedulesdirect.DefaultBaseURL) {
		id, err := url.PathUnescape(escaped)
		if err != nil {
			return nil, errIncomplete
		}
		sd := schedulesDirectLineup{id: strings.TrimSpace(id), username: header(cfg, HeaderUsername), passwordSHA1: header(cfg, HeaderPasswordSHA1)}
		if password := header(cfg, HeaderPassword); sd.passwordSHA1 == "" && password != "" {
			sd.passwordSHA1 = schedulesdirect.HashPassword(password)
		}
		if sd.id == "" || sd.username == "" || sd.passwordSHA1 == "" {
			return nil, errIncomplete
		}
		out.schedulesDirect = &sd
		return out, nil
	}
	if at(address, gracenote.DefaultBaseURL) && address.Path == gridPath {
		params := gracenote.GridParams{
			Country: query.Get("country"), PostalCode: query.Get("postalCode"), LineupID: query.Get("lineupId"),
			HeadendID: query.Get("headendId"), Device: query.Get("device"), Pref: query.Get("pref"),
		}
		if params.PostalCode == "" || params.LineupID == "" {
			return nil, errIncomplete
		}
		out.gracenote = &params
		return out, nil
	}
	return nil, nil
}

func at(address *url.URL, base string) bool {
	return strings.EqualFold(address.Scheme+"://"+address.Host, strings.TrimSuffix(base, pathOf(base)))
}

func pathOf(base string) string {
	parsed, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return parsed.Path
}

func header(cfg livetv.GuideSourceConfig, name string) string {
	for given, value := range cfg.Headers {
		if strings.EqualFold(given, name) {
			return value.Reveal()
		}
	}
	return ""
}

func boundedDays(days int) int {
	if days <= 0 {
		return defaultDays
	}
	return min(days, maxDays)
}
