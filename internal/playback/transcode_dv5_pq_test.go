package playback

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/prairie-server/prairie-server/internal/tonemap"
)

func dv5PQTranscodeOptsV3(t *testing.T) TranscodeOpts {
	t.Helper()
	return TranscodeOpts{
		InputPath: "/media/dv5.mkv", OutputDir: t.TempDir(), SourceVideoBitDepth: 10,
		TargetCodecVideo: "hevc", TargetCodecAudio: "aac", TargetResolution: "1080p",
		HWAccel: transcodeHWNVENC, DolbyVisionToPQ: true, SubtitleTrackIndex: -1,
	}
}

// TestDolbyVisionPQArgsUseCUDAGraphAndHDR10Encode verifies the
// server_dv5_to_hdr10 recipe decodes on CUDA, reshapes with tonemap_cuda and
// encodes HEVC Main 10 tagged PQ BT.2020, with no SDR tone-map step.
func TestDolbyVisionPQArgsUseCUDAGraphAndHDR10Encode(t *testing.T) {
	args := buildFFmpegArgs(dv5PQTranscodeOptsV3(t))
	joined := strings.Join(args, " ")
	vf := slices.Index(args, videoFilterOption)
	if vf < 0 || args[vf+1] != tonemap.DolbyVisionPQCUDAFilter(1080) {
		t.Fatalf("video filter is not the Dolby Vision PQ CUDA graph: %s", joined)
	}
	for _, want := range []string{"-hwaccel cuda", "-hwaccel_output_format cuda", "-c:v " + tonemap.DolbyVisionPQEncoder, strings.Join(tonemap.DolbyVisionPQOutputArgs(), " ")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args lack %q: %s", want, joined)
		}
	}
	for _, unwanted := range []string{"h264_nvenc", "bt709", "tonemap=hable"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("args contain %q: %s", unwanted, joined)
		}
	}
}

// TestValidateDolbyVisionPQOptsRejectsFallbacks verifies no fallback can turn
// the frozen recipe into a stream that is not the promised HDR10.
func TestValidateDolbyVisionPQOptsRejectsFallbacks(t *testing.T) {
	if err := validateDolbyVisionPQOpts(dv5PQTranscodeOptsV3(t)); err != nil {
		t.Fatalf("valid recipe rejected: %v", err)
	}
	cases := map[string]func(*TranscodeOpts){
		"tone map":         func(o *TranscodeOpts) { o.ToneMapMode = tonemap.ModeHardware },
		"h264 target":      func(o *TranscodeOpts) { o.TargetCodecVideo = "h264" },
		"vaapi":            func(o *TranscodeOpts) { o.HWAccel = transcodeHWVAAPI },
		"software decode":  func(o *TranscodeOpts) { o.SoftwareVideoDecode = true },
		"subtitle burn-in": func(o *TranscodeOpts) { o.SubtitleBurnIn, o.SubtitleTrackIndex = true, 0 },
		"bitstream filter": func(o *TranscodeOpts) { o.VideoBitstreamFilter = "dovi_rpu=strip=1" },
		"tone-map recipe":  func(o *TranscodeOpts) { o.ToneMapRecipeVersion = TransformationHDRToSDRToneMapRecipeVersionV3 },
		"tone-map policy":  func(o *TranscodeOpts) { o.ToneMapPolicy = tonemap.PolicyHardwareOnly },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			opts := dv5PQTranscodeOptsV3(t)
			mutate(&opts)
			if err := validateDolbyVisionPQOpts(opts); err == nil {
				t.Fatal("validateDolbyVisionPQOpts accepted a recipe that cannot run as frozen")
			}
			if err := validateToneMapOpts(opts); err == nil {
				t.Fatal("validateToneMapOpts accepted a recipe that cannot run as frozen")
			}
		})
	}
}

// TestResolveToneMapExecutorRoutesDolbyVisionPQ verifies the tone-map executor
// hands a Dolby Vision PQ recipe to its own resolver, which refuses one that
// also carries tone-map fields and one on a node without NVENC.
func TestResolveToneMapExecutorRoutesDolbyVisionPQ(t *testing.T) {
	opts := dv5PQTranscodeOptsV3(t)
	opts.ToneMapMode = tonemap.ModeHardware
	if _, err := ResolveToneMapExecutor(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "cannot combine") {
		t.Fatalf("tone-map fields on a Dolby Vision PQ recipe: err = %v", err)
	}
	opts = dv5PQTranscodeOptsV3(t)
	opts.HWAccel = "none"
	if _, err := ResolveToneMapExecutor(context.Background(), opts); !errors.Is(err, ErrToneMapExecutorUnavailable) {
		t.Fatalf("Dolby Vision PQ on a node without NVENC: err = %v", err)
	}
}
