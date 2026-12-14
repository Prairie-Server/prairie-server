package imageutil

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/prairie-server/prairie-server/internal/fspath"
)

// TestImageInputArgsSurviveMediaGuard checks that fspath.CommandContext keeps
// the image demuxer whitelist instead of adding its video-only one, which
// made every AVIF artwork encode fail with "Format not on whitelist".
func TestImageInputArgsSurviveMediaGuard(t *testing.T) {
	args := append([]string{"-hide_banner", "-y"}, imageInputArgs("/tmp/prairie-avif/in.bin")...)
	args = append(args, "-frames:v", "1", "-c:v", "libsvtav1", "/tmp/prairie-avif/out.avif")

	cmd := fspath.CommandContext(context.Background(), "ffmpeg", args...)
	got := cmd.Args[1:]

	if n := countFlag(got, "-format_whitelist"); n != 1 {
		t.Fatalf("want one -format_whitelist, got %d: %v", n, got)
	}
	i := slices.Index(got, "-format_whitelist")
	if got[i+1] != imageInputFormatWhitelist {
		t.Fatalf("format whitelist = %q, want %q", got[i+1], imageInputFormatWhitelist)
	}
	p := slices.Index(got, "-protocol_whitelist")
	if p < 0 || got[p+1] != "file" {
		t.Fatalf("want -protocol_whitelist file, got %v", got)
	}
	if in := slices.Index(got, "-i"); in < i || in < p {
		t.Fatalf("whitelists must come before -i: %v", got)
	}
	for _, d := range []string{"webp_pipe", "png_pipe", "jpeg_pipe"} {
		if !strings.Contains(imageInputFormatWhitelist, d) {
			t.Fatalf("whitelist is missing %s", d)
		}
	}
}

func countFlag(args []string, flag string) int {
	n := 0
	for _, a := range args {
		if a == flag {
			n++
		}
	}
	return n
}
