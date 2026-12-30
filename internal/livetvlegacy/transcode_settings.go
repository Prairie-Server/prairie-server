package livetvlegacy

import (
	"context"
	"strings"
)

// Live TV play-method policy.
const (
	// PlayMethodAuto lets client capabilities decide copy vs transcode.
	PlayMethodAuto = "auto"
	// PlayMethodCopy always hands the broadcast streams through untouched.
	PlayMethodCopy = "copy"
	// PlayMethodTranscode always re-encodes, whatever the client claims.
	PlayMethodTranscode = "transcode"
)

// DefaultLiveTranscodeLeadSegments is how many segments a re-encoding session
// produces before its playlist is advertised. A transcode's output rate wobbles
// with scene complexity, and a player that starts with one segment of buffer
// stalls on the first dip.
const DefaultLiveTranscodeLeadSegments = 3

// DefaultLiveCopyLeadSegments is the same lead for a stream-copy session.
//
// Copy sessions used to advertise their playlist after a single segment, on the
// reasoning that a copy is already realtime. That conflates two different things:
// realtime describes whether FFmpeg keeps up with the source, not whether the
// player has anything buffered. With one-second segments the player attached at
// the live edge holding one second of media, so the first network or decode
// hiccup drained it -- which is why a channel would sometimes play for minutes
// and sometimes stop after four segments.
//
// The cost is tune latency: the playlist is advertised once this many segments
// exist, so this is roughly this many seconds before playback starts. Trading a
// few seconds of tune time for a buffer the player can actually spend is worth
// it on a living-room client, which cannot recover from an underrun as
// gracefully as a browser can.
const DefaultLiveCopyLeadSegments = 4

// TranscodeSettings is the operator-facing policy for live sessions. Values are
// read per tune so an admin change applies to the next channel start without a
// server restart.
type TranscodeSettings struct {
	// HWAccel is "auto", "nvenc", "qsv", "vaapi", or "none".
	HWAccel string
	// HWDecode is "auto", "on", or "off" — hardware decode of the broadcast.
	HWDecode string
	// EncoderPreset is "low_latency", "balanced", or "quality".
	EncoderPreset string
	// FrameRateCap is "source", "60", or "30".
	FrameRateCap string
	// MaxResolution is "source", "1080p", or "720p".
	MaxResolution string
	// PlayMethod forces copy or transcode; "auto" follows client capabilities.
	PlayMethod string
	// MaxTranscodes bounds concurrent encoding sessions; 0 uses the default and
	// a negative value disables the limit.
	MaxTranscodes int
}

// SettingsProvider supplies the current live transcode policy.
type SettingsProvider func(ctx context.Context) TranscodeSettings

// frameRateCap normalizes the configured cap into what ffmpeg should receive.
// "source" (the default) keeps the broadcast frame rate — capping is a fallback
// for hardware that cannot keep up, not a default.
func (s TranscodeSettings) frameRateCap() string {
	switch strings.ToLower(strings.TrimSpace(s.FrameRateCap)) {
	case "30":
		return "30"
	case "60":
		return "60"
	default:
		return ""
	}
}

// resolutionCap normalizes the configured ceiling. "source" keeps broadcast
// resolution; anything at or above it would upscale, so only real reductions
// are honored.
func (s TranscodeSettings) resolutionCap() string {
	return liveDownscaleResolution(s.MaxResolution)
}

// applyTo folds operator policy into a capability-derived plan.
func (s TranscodeSettings) applyTo(plan StreamPlan, source SourceCodecs) StreamPlan {
	switch strings.ToLower(strings.TrimSpace(s.PlayMethod)) {
	case PlayMethodCopy:
		plan.VideoCodec = "copy"
		plan.MaxResolution = ""
		// AC-4 has no MPEG-TS mapping, so copying it would drop the sound.
		if strings.EqualFold(source.Audio, "ac4") {
			plan.AudioCodec = "aac"
			plan.AudioChannels = max(plan.AudioChannels, 2)
			return plan
		}
		plan.AudioCodec = "copy"
		plan.AudioChannels = 0
		return plan
	case PlayMethodTranscode:
		plan.VideoCodec = "h264"
		if plan.AudioCodec == "" || strings.EqualFold(plan.AudioCodec, "copy") {
			plan.AudioCodec = "aac"
			if plan.AudioChannels == 0 {
				plan.AudioChannels = 2
			}
		}
	}
	// An operator ceiling only ever lowers what the client asked for.
	if capped := s.resolutionCap(); capped != "" && plan.TranscodesVideo() {
		if plan.MaxResolution == "" || resolutionRank(capped) < resolutionRank(plan.MaxResolution) {
			plan.MaxResolution = capped
		}
	}
	return plan
}

// splitCodecList parses the stored comma-separated capability list.
func splitCodecList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// joinCodecList renders a capability list for storage.
func joinCodecList(values []string) string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, ",")
}

// resolutionRank orders resolution labels so the smaller ceiling wins.
func resolutionRank(resolution string) int {
	switch strings.ToLower(strings.TrimSpace(resolution)) {
	case "328p":
		return 1
	case "420p":
		return 2
	case "480p":
		return 3
	case "720p":
		return 4
	case "1080p":
		return 5
	case "2160p":
		return 6
	default:
		return 99
	}
}
