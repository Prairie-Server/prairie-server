package playback

import (
	"strings"
	"testing"
)

func TestBuildLiveRecordArgs(t *testing.T) {
	args := func(audio string) string {
		return strings.Join(buildLiveRecordArgs(LiveRecordOpts{InputURL: "in", OutputPath: "out.ts", SourceAudioCodec: audio}), " ")
	}
	for _, audio := range []string{"", "ac3"} {
		if got := args(audio); !strings.Contains(got, "-map 0 -c copy -f mpegts out.ts") {
			t.Errorf("%q recording is not a plain copy: %s", audio, got)
		}
	}
	got := args("AC4")
	if !strings.Contains(got, "-c:v copy") || !strings.Contains(got, "-c:a ac3") || strings.Contains(got, "-c copy") {
		t.Errorf("AC-4 recording must encode only the audio: %s", got)
	}
	if !strings.Contains(got, "-map 0:s? ") || !strings.Contains(got, "-c:s copy") {
		t.Errorf("AC-4 recording drops subtitles: %s", got)
	}
}
