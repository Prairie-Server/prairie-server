package playback

import (
	"strings"

	"github.com/prairie-server/prairie-server/internal/mediatrack"
	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/userstore"
)

const (
	// OriginalLanguageSentinel is the value stored in audio language preference
	// columns to mean "use the media item's original language."
	OriginalLanguageSentinel = mediatrack.OriginalLanguageSentinel

	// OriginalLanguageTag is the settings-contract spelling of the same choice
	// for playback.audio_language.
	OriginalLanguageTag = mediatrack.OriginalLanguageTag
)

// AudioTrackPreference holds a per-series audio track preference.
type AudioTrackPreference = mediatrack.AudioTrackPreference

// IsOriginalLanguagePreference reports whether a stored audio language
// preference means the media item's original language.
func IsOriginalLanguagePreference(preference string) bool {
	return mediatrack.IsOriginalLanguagePreference(preference)
}

// ResolveAudioLanguage returns the language SelectAudioTrack should prefer for
// a resolved playback.audio_language: the item's original language when it is
// unset or an original-language alias.
func ResolveAudioLanguage(preference string, original func() string) (language string, usesOriginal bool) {
	return mediatrack.ResolveAudioLanguage(preference, original)
}

// SelectAudioTrack determines which audio track to use based on preferences.
func SelectAudioTrack(tracks []models.AudioTrack, preferredLang string, seriesPref *AudioTrackPreference) int {
	return mediatrack.SelectAudioTrack(tracks, preferredLang, seriesPref)
}

// SavedAudioTrackChosen reports whether SelectAudioTrack chose the track by
// the viewer's saved series identity rather than by language or the file's
// default flag.
func SavedAudioTrackChosen(tracks []models.AudioTrack, pref *AudioTrackPreference, chosen int) bool {
	return mediatrack.SavedAudioTrackChosen(tracks, pref, chosen)
}

// AudioTrackDecodable reports whether FFmpeg can decode tracks[index] of a
// probed file whose file-level audio codec is fileCodec.
func AudioTrackDecodable(tracks []models.AudioTrack, index int, fileCodec string) bool {
	return mediatrack.AudioTrackDecodable(tracks, index, fileCodec)
}

// AnyAudioTrackDecodable reports whether any of a file's audio tracks passes
// AudioTrackDecodable.
func AnyAudioTrackDecodable(tracks []models.AudioTrack, fileCodec string) bool {
	return mediatrack.AnyAudioTrackDecodable(tracks, fileCodec)
}

// MatchAudioTrackAcrossVersions maps a selection made against one file's
// audio inventory onto another version of the same content.
func MatchAudioTrackAcrossVersions(
	requestedTracks []models.AudioTrack,
	effectiveTracks []models.AudioTrack,
	requestedIndex int,
) int {
	return mediatrack.MatchAudioTrackAcrossVersions(requestedTracks, effectiveTracks, requestedIndex)
}

// MatchAudioTrack returns the track in tracks closest to wanted.
func MatchAudioTrack(tracks []models.AudioTrack, wanted models.AudioTrack, ordinal int) int {
	return mediatrack.MatchAudioTrack(tracks, wanted, ordinal)
}

// AudioTrackSignatureFromTrack converts a probed audio track into the stable
// signature persisted for series-level sticky audio preferences.
func AudioTrackSignatureFromTrack(track models.AudioTrack) *userstore.AudioTrackSignature {
	return mediatrack.AudioTrackSignatureFromTrack(track)
}

// AtmosAudioTrack reports whether the track's profile or layout names Dolby
// Atmos (JOC is the E-AC-3 carriage).
func AtmosAudioTrack(track models.AudioTrack) bool {
	return mediatrack.AtmosAudioTrack(track)
}

// BrowserSupportsAudioCodec returns true if the given audio codec can be
// played natively by web browsers without transcoding.
func BrowserSupportsAudioCodec(codec string) bool {
	switch strings.ToLower(codec) {
	case "aac", "mp3", "opus", "vorbis", "flac":
		return true
	default:
		return false
	}
}

// IsFragileLosslessAudioCodec reports codecs whose software decode path is
// unreliable under HLS remux/transcode — notably TrueHD/MLP (quant_step_size
// larger than huff_lsbs warnings that stall AAC muxing).
func IsFragileLosslessAudioCodec(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	if c == "" {
		return false
	}
	return strings.Contains(c, "truehd") || strings.Contains(c, "mlp")
}

// PreferTranscodeFriendlyAudioTrack picks a more reliable source track when
// re-encoding fragile lossless codecs (TrueHD/MLP) to AAC. Prefers a
// same-language AAC/EAC3/AC3 companion when present; otherwise returns the
// originally selected index so the caller can still force a stereo downmix.
func PreferTranscodeFriendlyAudioTrack(tracks []models.AudioTrack, selected int) int {
	if len(tracks) == 0 {
		return selected
	}
	if selected < 0 || selected >= len(tracks) {
		// Preserve the caller's ordinal when the inventory is incomplete —
		// remapping an out-of-range selection to 0 would silently change the
		// stream the client asked for.
		return selected
	}
	if !IsFragileLosslessAudioCodec(tracks[selected].Codec) {
		return selected
	}

	lang := tracks[selected].Language
	preferOrder := []string{"aac", "eac3", "ac3", "mp3", "opus"}

	pick := func(requireLang bool) int {
		for _, want := range preferOrder {
			for i, t := range tracks {
				if i == selected {
					continue
				}
				if requireLang && lang != "" && t.Language != "" && !mediatrack.LangMatch(t.Language, lang) {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(t.Codec), want) {
					return i
				}
			}
		}
		return -1
	}

	if idx := pick(true); idx >= 0 {
		return idx
	}
	if idx := pick(false); idx >= 0 {
		return idx
	}
	return selected
}

// AudioTrackCodecAt returns the codec string for tracks[index], or empty when
// the inventory is missing / out of range.
func AudioTrackCodecAt(tracks []models.AudioTrack, index int) string {
	if index < 0 || index >= len(tracks) {
		return ""
	}
	return tracks[index].Codec
}

// AudioTrackChannelsAt returns the channel count for tracks[index], or 0 when
// the inventory is missing / out of range.
//
// 0 is a meaningful answer: EffectiveAudioChannels treats it as "the source
// count is unknown" and falls back to the client's ceiling alone, rather than
// assuming mono and collapsing a surround mix.
func AudioTrackChannelsAt(tracks []models.AudioTrack, index int) int {
	if index < 0 || index >= len(tracks) {
		return 0
	}
	return tracks[index].Channels
}

// SelectClientPlayableAudioTrack finds the best track the client can decode
// itself, so an unplayable default can be answered by choosing a different
// track rather than by re-encoding.
//
// This is the difference between "the TV cannot play this audio" and "the TV
// cannot play this file". A Blu-ray remux typically ships a lossless default
// (TrueHD/DTS-HD) alongside a lossy companion in the same language, and the
// companion is usually both decodable and multichannel. Copying it beats
// re-encoding the lossless track on every axis: no CPU, no quality loss, and
// surround survives instead of being downmixed to stereo.
//
// Preference order, strongest first:
//
//  1. The client claims the codec. A track it cannot decode is no use however
//     good it is.
//  2. Same language as the originally selected track. Correct language in
//     stereo beats the wrong language in 5.1.
//  3. Most channels, bounded by maxChannels. A client that declared a 5.1
//     ceiling gains nothing from a 7.1 track and may fail on it outright.
//  4. Lowest index, so the choice is deterministic for equal candidates.
//
// Reports false when no track qualifies, leaving the caller to fall back to
// re-encoding. maxChannels <= 0 means the client declared no ceiling, in which
// case channel count is still preferred but nothing is excluded for it -- a
// decodable track is better than a re-encode either way.
func SelectClientPlayableAudioTrack(
	tracks []models.AudioTrack,
	selected int,
	claimedCodecs []string,
	maxChannels int,
) (int, bool) {
	if len(tracks) == 0 || len(claimedCodecs) == 0 {
		return selected, false
	}

	preferredLang := ""
	if selected >= 0 && selected < len(tracks) {
		preferredLang = tracks[selected].Language
	}

	best := -1
	bestLangMatch := false
	bestChannels := -1
	for i, track := range tracks {
		if !audioCodecClaimed(claimedCodecs, track.Codec) {
			continue
		}
		// A track above the client's ceiling is exactly what this exists to
		// avoid handing over.
		if maxChannels > 0 && track.Channels > maxChannels {
			continue
		}

		langMatch := preferredLang == "" || track.Language == "" ||
			mediatrack.LangMatch(track.Language, preferredLang)
		if best < 0 ||
			(langMatch && !bestLangMatch) ||
			(langMatch == bestLangMatch && track.Channels > bestChannels) {
			best, bestLangMatch, bestChannels = i, langMatch, track.Channels
		}
	}
	if best < 0 {
		return selected, false
	}
	return best, true
}

// audioCodecClaimed reports whether a capability list names a codec, comparing
// both sides through normalizeAudioCodecForRemux.
func audioCodecClaimed(list []string, codec string) bool {
	normalized := normalizeAudioCodecForRemux(codec)
	if normalized == "" {
		return false
	}
	for _, candidate := range list {
		if normalizeAudioCodecForRemux(candidate) == normalized {
			return true
		}
	}
	return false
}

func normalizeAudioCodecForRemux(codec string) string {
	normalized := strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(strings.ToLower(strings.TrimSpace(codec)))
	switch normalized {
	case "aac", "mp4a", "aaclc", "heaac":
		return "aac"
	case "ac3", "dolbydigital":
		return "ac3"
	case "eac3", "ec3", "dolbydigitalplus", "ddp":
		return "eac3"
	case "dts", "dtshd", "dtshdma", "dtsx":
		return "dts"
	case "truehd", "mlp":
		return "truehd"
	default:
		return normalized
	}
}

// FallbackAudioLanguage is mediatrack.FallbackAudioLanguage.
func FallbackAudioLanguage(candidates ...string) string {
	return mediatrack.FallbackAudioLanguage(candidates...)
}
