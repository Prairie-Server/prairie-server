package autofetch

import (
	"slices"
	"testing"

	"github.com/prairie-server/prairie-server/internal/subtitles"
)

func TestChoose(t *testing.T) {
	movie := subtitles.DownloadTarget{}
	episode := subtitles.DownloadTarget{Season: 1, Episode: 5}
	double := subtitles.DownloadTarget{Season: 1, Episode: 5, EndEpisode: 6}
	result := func(id, language, release string, score float64) subtitles.SubtitleResult {
		return subtitles.SubtitleResult{ID: id, Provider: "subdl", Language: language, ReleaseName: release, Score: score}
	}
	tests := []struct {
		name     string
		target   subtitles.DownloadTarget
		language string
		results  []subtitles.SubtitleResult
		want     []string
	}{
		{"best score first", movie, "en", []subtitles.SubtitleResult{
			result("ok", "en", "Movie.1999.DVDRip", 75), result("best", "en", "Movie.1999.1080p", 90), result("weak", "en", "Movie", 50),
		}, []string{"best", "ok"}},
		{"forced tracks are skipped", movie, "en", []subtitles.SubtitleResult{
			result("forced", "en", "Movie.1999.FORCED", 90), result("foreign", "en", "Movie 1999 Foreign Parts Only", 90),
		}, nil},
		{"a movie refuses episodes and seasons", movie, "en", []subtitles.SubtitleResult{
			result("episode", "en", "Movie.S01E05", 90), result("season", "en", "Movie Season 1", 90),
		}, nil},
		{"other languages are skipped", movie, "pt-BR", []subtitles.SubtitleResult{
			result("es", "es", "Movie.1999", 90), result("pt-PT", "pt-PT", "Movie.1999", 90),
			result("pt", "pt", "Movie.1999", 80), result("pt-BR", "pt-BR", "Movie.1999", 75),
		}, []string{"pt", "pt-BR"}},
		{"only the same episode", episode, "en", []subtitles.SubtitleResult{
			result("other", "en", "Show.S01E06.1080p", 95), result("season", "en", "Show.S02E05", 95),
			result("double", "en", "Show.S01E05E06", 95), result("pack", "en", "Show.S01", 95),
			result("same", "en", "Show.S01E05.720p", 64), result("cross", "en", "Show 1x05", 64),
		}, []string{"same", "cross"}},
		{"a double episode needs both halves", double, "en", []subtitles.SubtitleResult{
			result("half", "en", "Show.S01E05", 95), result("dash", "en", "Show.S01E05-E06", 90),
			result("joined", "en", "Show.S01E05E06", 80), result("short", "en", "Show.S01E05-06", 70),
		}, []string{"dash", "joined", "short"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, r := range choose(Found{Results: tc.results, Target: tc.target}, tc.language) {
				got = append(got, r.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("choose = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestChoosePrefersPlainThenPopular(t *testing.T) {
	results := []subtitles.SubtitleResult{
		{ID: "hi", Language: "en", ReleaseName: "Movie", Score: 75, HearingImpaired: true, Downloads: 900},
		{ID: "few", Language: "en", ReleaseName: "Movie", Score: 75, Downloads: 1},
		{ID: "many", Language: "en", ReleaseName: "Movie", Score: 75, Downloads: 50},
	}
	got := choose(Found{Results: results}, "en")
	if len(got) != 3 || got[0].ID != "many" || got[1].ID != "few" || got[2].ID != "hi" {
		t.Fatalf("choose = %+v", got)
	}
}
