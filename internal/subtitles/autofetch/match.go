package autofetch

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/prairie-server/prairie-server/internal/lang"
	"github.com/prairie-server/prairie-server/internal/subtitles"
)

// minScore is the lowest provider match score that is downloaded unattended.
// A movie's title alone scores 50 and its title and year 75; an episode's
// title, season and episode score 64.
const minScore = 60

var (
	// episodeMarker reads S01E05, S01E05-E06, S01E05E06 and S01E05-06.
	episodeMarker = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,2})[ ._-]*e(\d{1,3})(?:[ ._]*(?:-[ ._]*e?|e)(\d{1,3}))?(?:[^0-9a-z]|$)`)
	// crossMarker reads 1x05.
	crossMarker  = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(\d{1,2})x(\d{2,3})(?:[^0-9a-z]|$)`)
	seasonMarker = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s\d{1,2}|season[ ._-]*\d{1,2})(?:[^0-9a-z]|$)`)
	forcedMarker = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:forced|foreign[ ._-]*parts?(?:[ ._-]*only)?)(?:[^0-9a-z]|$)`)
)

// choose returns the results good enough to download unattended, best first.
// The search score alone can't decide: an episode's title and year outscore the
// bar for any other episode of the series.
func choose(found Found, language string) []subtitles.SubtitleResult {
	var kept []subtitles.SubtitleResult
	for _, result := range found.Results {
		if result.Score < minScore || forcedMarker.MatchString(result.ReleaseName) ||
			!languageMatches(subtitles.NormalizeProviderLanguage(result.Provider, result.Language), language) ||
			!episodeMatches(result.ReleaseName, found.Target) {
			continue
		}
		kept = append(kept, result)
	}
	slices.SortStableFunc(kept, func(a, b subtitles.SubtitleResult) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		if a.HearingImpaired != b.HearingImpaired {
			if a.HearingImpaired {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.Downloads, a.Downloads)
	})
	return kept
}

// episodeMatches reports whether a release name is for exactly the target's
// episodes, or, for a movie, for no episode at all.
func episodeMatches(release string, target subtitles.DownloadTarget) bool {
	season, first, last, ok := parseEpisode(release)
	if target.Episode <= 0 {
		return !ok && !seasonMarker.MatchString(release)
	}
	return ok && season == target.Season && first == target.Episode && last == max(target.Episode, target.EndEpisode)
}

func parseEpisode(release string) (season, first, last int, ok bool) {
	match := episodeMarker.FindStringSubmatch(release)
	if match == nil {
		match = crossMarker.FindStringSubmatch(release)
	}
	if match == nil {
		return 0, 0, 0, false
	}
	season, _ = strconv.Atoi(match[1])
	first, _ = strconv.Atoi(match[2])
	last = first
	if len(match) > 3 && match[3] != "" {
		last, _ = strconv.Atoi(match[3])
	}
	return season, first, last, true
}

// languageMatches accepts a result in the wanted language. A regional or
// script variant is refused only when both sides name one and they differ, so
// "pt" serves "pt-BR" but "pt-PT" does not.
func languageMatches(result, wanted string) bool {
	resultBase, resultVariant := splitLanguage(result)
	wantedBase, wantedVariant := splitLanguage(wanted)
	return resultBase != "" && resultBase == wantedBase &&
		(resultVariant == "" || wantedVariant == "" || resultVariant == wantedVariant)
}

func splitLanguage(value string) (base, variant string) {
	value = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "_", "-"))
	base, variant, _ = strings.Cut(value, "-")
	return strings.ToLower(lang.Canonical(base)), variant
}

// parseLanguages reads the languages setting, dropping repeats.
func parseLanguages(value string) []string {
	var languages []string
	for part := range strings.SplitSeq(value, ",") {
		if part = strings.TrimSpace(part); part != "" && !slices.Contains(languages, part) {
			languages = append(languages, part)
		}
	}
	return languages
}
