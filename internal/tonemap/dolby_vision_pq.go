package tonemap

import (
	"context"
	"strconv"
)

// ModeDolbyVisionPQ identifies an executor that reshapes a Dolby Vision
// profile 5 stream with its RPU and writes HDR10 (PQ, BT.2020, 10-bit) instead
// of SDR. It is its own capability entry so the HDR-to-SDR paths, which only
// look at ModeHardware and ModeSoftware, never pick it up.
const ModeDolbyVisionPQ Mode = "dolby_vision_pq"

// DolbyVisionPQEncoder is the encoder the Dolby Vision to PQ route writes
// with. HDR10 needs a 10-bit HEVC Main10 stream.
const DolbyVisionPQEncoder = "hevc_nvenc"

// DolbyVisionPQCUDAFilter builds the CUDA graph that applies a Dolby Vision
// RPU and outputs PQ BT.2020 in P010. The setparams stage declares the PQ
// BT.2020 signal so tonemap_cuda accepts frames whose RPU is missing; with an
// RPU present the RPU drives the reshaping. When height > 0 the frame is then
// scaled on the GPU, keeping P010.
func DolbyVisionPQCUDAFilter(height int) string {
	stage := SourceParameters(SourceDolbyVision) + "," + HardwareFilterCUDA +
		"=apply_dovi=1:transfer=smpte2084:primaries=bt2020:matrix=bt2020:format=p010:tonemap=bt2390"
	if height > 0 {
		stage += ",scale_cuda=w=-2:h=" + strconv.Itoa(height) + ":format=p010"
	}
	return stage
}

// DolbyVisionPQOutputArgs are the encoder arguments that tag the HEVC output
// as HDR10.
func DolbyVisionPQOutputArgs() []string {
	return []string{
		"-profile:v", "main10",
		"-color_range", "tv",
		"-color_primaries", "bt2020",
		"-color_trc", "smpte2084",
		"-colorspace", "bt2020nc",
	}
}

// dolbyVisionPQSmokeArgs runs the Dolby Vision to PQ graph on one frame of the
// probe fixture on one CUDA device. No scaling: NVENC refuses frames below its
// minimum size and the fixture is small.
func dolbyVisionPQSmokeArgs(fixturePath, device string) []string {
	if device == "" {
		device = "0"
	}
	args := []string{ffmpegHideBannerArg, ffmpegLogLevelArg, ffmpegErrorLogLevel}
	args = append(args, CUDAInitDeviceArgs("cu", device)...)
	args = append(args,
		"-filter_hw_device", "cu", "-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
		"-f", codecHEVC, "-i", fixturePath,
		"-vf", DolbyVisionPQCUDAFilter(0),
		"-frames:v", "1", "-c:v", DolbyVisionPQEncoder, "-profile:v", "main10", "-f", "null", "-",
	)
	return args
}

// probeDolbyVisionPQCapability reports the NVENC Dolby Vision to PQ capability
// when the build lists tonemap_cuda, scale_cuda and hevc_nvenc and the
// one-frame smoke passes on every configured device. It runs only once the
// NVENC tone-map capability has been found, so nodes without NVENC run no
// extra command. Its smoke carries apply_dovi, so a failure is optional and
// never discards the tone-map capabilities.
func probeDolbyVisionPQCapability(
	ctx context.Context,
	run CommandRunner,
	ffmpegPath, fixturePath, backend string,
	devices []string,
	filters, encoders []byte,
) (Capability, bool) {
	if backend != BackendNVENC || len(devices) == 0 ||
		!FilterListingHas(filters, HardwareFilterCUDA) || !FilterListingHas(filters, "scale_cuda") ||
		!hasToken(encoders, DolbyVisionPQEncoder) {
		return Capability{}, false
	}
	for _, device := range devices {
		if _, err := runBoundedWithTimeout(ctx, hardwareProbeCommandTimeout(backend), run, ffmpegPath, dolbyVisionPQSmokeArgs(fixturePath, device)...); err != nil {
			return Capability{}, false
		}
	}
	return Capability{Mode: ModeDolbyVisionPQ, Backend: BackendNVENC, Filter: HardwareFilterCUDA, SourceKinds: []SourceKind{SourceDolbyVision}}, true
}
