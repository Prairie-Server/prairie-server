package tonemap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const dolbyVisionPQCUDAListing = " .S. zscale V->V\n" +
	" .S. sidedata V->V\n" +
	" .S. scale_cuda V->V\n" +
	" .S. tonemapx V->V\n" +
	" .S. tonemap_cuda V->V\n"

func TestDolbyVisionPQCUDAFilterOutputsPQBT2020(t *testing.T) {
	want := "setparams=range=tv:color_primaries=bt2020:color_trc=smpte2084:colorspace=bt2020nc," +
		"tonemap_cuda=apply_dovi=1:transfer=smpte2084:primaries=bt2020:matrix=bt2020:format=p010:tonemap=bt2390"
	if got := DolbyVisionPQCUDAFilter(0); got != want {
		t.Fatalf("DolbyVisionPQCUDAFilter(0) = %q, want %q", got, want)
	}
	if got := DolbyVisionPQCUDAFilter(1080); got != want+",scale_cuda=w=-2:h=1080:format=p010" {
		t.Fatalf("DolbyVisionPQCUDAFilter(1080) = %q, want a P010 scale_cuda after the PQ stage", got)
	}
}

func TestProbeAddsDolbyVisionPQCapabilityWhenSmokePasses(t *testing.T) {
	resetProbeCache(t)
	var dvSmokes []string
	runner := listingRunner(nil, dolbyVisionPQCUDAListing, "libx264 h264_nvenc hevc_nvenc", func(args string) ([]byte, error) {
		if strings.Contains(args, "hevc_nvenc") {
			dvSmokes = append(dvSmokes, args)
		}
		return nil, nil
	})

	got := ProbeWithRunner(context.Background(), "/prairie-dvpq-ok", BackendNVENC, "0,1", runner)
	if !got.Supports(ModeDolbyVisionPQ, SourceDolbyVision) {
		t.Fatalf("capabilities = %+v, want the Dolby Vision PQ capability", got)
	}
	if got.BackendFor(ModeDolbyVisionPQ, SourceDolbyVision) != BackendNVENC {
		t.Fatalf("backend = %q, want nvenc", got.BackendFor(ModeDolbyVisionPQ, SourceDolbyVision))
	}
	if got.Supports(ModeDolbyVisionPQ, SourcePQ) {
		t.Fatal("the Dolby Vision PQ capability must only cover Dolby Vision sources")
	}
	if len(dvSmokes) != 2 {
		t.Fatalf("Dolby Vision PQ smokes = %d, want one per device", len(dvSmokes))
	}
	for _, args := range dvSmokes {
		if !strings.Contains(args, "apply_dovi=1") || !strings.Contains(args, "-profile:v main10") || strings.Contains(args, "scale_cuda") {
			t.Fatalf("smoke args = %q, want an unscaled apply_dovi Main10 encode", args)
		}
	}
	if !got.Supports(ModeHardware, SourcePQ) {
		t.Fatal("the HDR-to-SDR hardware capability must stay")
	}
	if mode := got.PreferredMode(PolicyHardwareThenSoftware, SourceDolbyVision); mode == ModeDolbyVisionPQ {
		t.Fatal("PreferredMode must never pick the Dolby Vision PQ mode for an SDR tone map")
	}
}

func TestProbeDolbyVisionPQSmokeFailureKeepsToneMapCapabilities(t *testing.T) {
	resetProbeCache(t)
	runner := listingRunner(nil, dolbyVisionPQCUDAListing, "libx264 h264_nvenc hevc_nvenc", func(args string) ([]byte, error) {
		if strings.Contains(args, "hevc_nvenc") {
			return []byte("No DOVI metadata"), errors.New("exit status 1")
		}
		return nil, nil
	})

	got := ProbeWithRunner(context.Background(), "/prairie-dvpq-fail", BackendNVENC, "0", runner)
	if got.Supports(ModeDolbyVisionPQ, SourceDolbyVision) {
		t.Fatal("a failed smoke must not advertise the Dolby Vision PQ capability")
	}
	if !got.Supports(ModeHardware, SourcePQ) || !got.Supports(ModeSoftware, SourcePQ) {
		t.Fatalf("capabilities = %+v, want the tone-map capabilities kept", got)
	}
}

func TestProbeSkipsDolbyVisionPQWithoutHEVCNVENC(t *testing.T) {
	resetProbeCache(t)
	dvSmokes := 0
	runner := listingRunner(nil, dolbyVisionPQCUDAListing, "libx264 h264_nvenc", func(args string) ([]byte, error) {
		if strings.Contains(args, "main10") {
			dvSmokes++
		}
		return nil, nil
	})

	got := ProbeWithRunner(context.Background(), "/prairie-dvpq-noenc", BackendNVENC, "0", runner)
	if got.Supports(ModeDolbyVisionPQ, SourceDolbyVision) || dvSmokes != 0 {
		t.Fatalf("capability = %v, smokes = %d; want neither without hevc_nvenc", got.Supports(ModeDolbyVisionPQ, SourceDolbyVision), dvSmokes)
	}
}

func TestProbeSkipsDolbyVisionPQOnOtherBackends(t *testing.T) {
	resetProbeCache(t)
	got := ProbeWithRunner(context.Background(), "/prairie-dvpq-sw", "", "", listingRunner(nil, dolbyVisionPQCUDAListing+softwareListing, "libx264 hevc_nvenc", nil))
	if got.Supports(ModeDolbyVisionPQ, SourceDolbyVision) {
		t.Fatal("a node without the NVENC backend must not advertise the Dolby Vision PQ capability")
	}
}

// softwareListing lists every filter the tonemapx software executor needs.
const softwareListing = " .S. zscale V->V\n .S. tonemapx V->V\n .S. sidedata V->V\n"
