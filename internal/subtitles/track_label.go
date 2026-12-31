package subtitles

import (
	aitranslate "github.com/prairie-server/prairie-server/internal/ai/translate"
)

// TrackLabel is the name players show for a stored subtitle: its language.
// Providers put every release a subtitle fits in ReleaseName, which can run to
// many lines, so that stays in the subtitle search and admin screens. AI
// subtitles keep their own short name, which says how they were made.
func (s DownloadedSubtitle) TrackLabel() string {
	if s.ReleaseName != "" && (s.Provider == ProviderTranscribed || s.Provider == ProviderTranslated) {
		return s.ReleaseName
	}
	return aitranslate.LanguageDisplayName(s.Language)
}
