package apiv2

import (
	"context"
	"os"
	"time"

	catalogpkg "github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/trailers"
)

const fixtureTrailerKey = "abcdefghijk"

type fakeTrailers struct{}

func (fakeTrailers) Authorize(_ context.Context, _ trailers.Identity, _, siteKey string, _ catalogpkg.AccessFilter, _ time.Time) (string, time.Time, error) {
	if siteKey != fixtureTrailerKey {
		return "", time.Time{}, trailers.ErrNotFound
	}
	return "fixture-trailer-grant", time.Date(2026, 1, 2, 3, 34, 5, 0, time.UTC), nil
}

func (fakeTrailers) OpenGrant(context.Context, string, string, string) (trailers.Download, *os.File, os.FileInfo, error) {
	return trailers.Download{}, nil, nil, trailers.ErrGrant
}

func trailerFixtureCases() []fixtureCase {
	const videos = Prefix + "/catalog/items/movie:heat-1995/videos/"
	return []fixtureCase{
		{name: "trailer_playback", operationID: "createTrailerPlayback", method: "POST", path: videos + fixtureTrailerKey + "/playback", headers: themeSongHeaders(), status: 200, assertHeaders: []string{"Content-Type", "Cache-Control"}, schema: "#/components/schemas/TrailerPlayback", scenario: "A login and verified profile receive a short-lived, non-cacheable grant for a downloaded trailer."},
		{name: "trailer_playback_not_downloaded", operationID: "createTrailerPlayback", method: "POST", path: videos + "zzzzzzzzzzz/playback", headers: themeSongHeaders(), status: 404, assertHeaders: []string{"Content-Type"}, schema: "#/components/schemas/Problem", scenario: "A trailer the server has not downloaded cannot be played from it."},
		{name: "trailer_playback_unauthorized", operationID: "createTrailerPlayback", method: "POST", path: videos + fixtureTrailerKey + "/playback", status: 401, assertHeaders: []string{"Content-Type"}, schema: "#/components/schemas/Problem", scenario: "Trailer playback cannot be granted without account authentication."},
	}
}
