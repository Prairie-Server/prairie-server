package subtitles

import "testing"

func TestTrackLabel(t *testing.T) {
	for name, tc := range map[string]struct {
		sub  DownloadedSubtitle
		want string
	}{
		"provider release list": {DownloadedSubtitle{Provider: "subsource", Language: "en", ReleaseName: "Movie.1999.1080p Movie.1999.720p"}, "English"},
		"upload":                {DownloadedSubtitle{Provider: ProviderUpload, Language: "pt-BR", ReleaseName: "file.srt"}, "Brazilian Portuguese"},
		"no release":            {DownloadedSubtitle{Provider: "subdl", Language: "fr"}, "French"},
		"AI translation":        {DownloadedSubtitle{Provider: ProviderTranslated, Language: "fr", ReleaseName: "English → French (AI)"}, "English → French (AI)"},
		"AI without a name":     {DownloadedSubtitle{Provider: ProviderTranscribed, Language: "en"}, "English"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.sub.TrackLabel(); got != tc.want {
				t.Errorf("TrackLabel() = %q, want %q", got, tc.want)
			}
		})
	}
}
