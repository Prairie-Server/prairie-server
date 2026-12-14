package playback

import (
	"slices"
	"testing"

	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/tonemap"
)

// dv5FixtureV3 is a single-layer Profile 5 source: IPT-PQ-c2 base layer that
// only the RPU reshaping turns into a viewable picture.
func dv5FixtureV3() *models.MediaFile {
	file := detailedFixtureFileV3()
	track := &file.VideoTracks[0]
	track.DVProfile = 5
	track.DVBLCompatID = 0
	track.DVConfigPresent = true
	track.DVBLCompatIDPresent = true
	track.DVBLPresent = true
	track.DVRPUPresent = true
	track.VideoRangeType = "DOVI"
	return file
}

// dv5RegistryV3 is a CUDA node: H.264 and HEVC encodes, the SDR tone-map and,
// when dv5 is set, the server_dv5_to_hdr10 executor.
func dv5RegistryV3(dv5 bool) *TransformationRegistryV3 {
	return NewTransformationRegistryV3([]TransformationSpecV3{
		{Name: TransformationAudioToAACV3, RecipeVersion: TransformationAudioToAACRecipeVersionV3, Available: true},
		{Name: TransformationVideoToH264V3, RecipeVersion: TransformationVideoToH264RecipeVersionV3, Available: true},
		{Name: TransformationVideoToHEVCV3, RecipeVersion: TransformationVideoToHEVCRecipeVersionV3, Available: true},
		{Name: TransformationHDRToSDRToneMapV3, RecipeVersion: TransformationHDRToSDRToneMapRecipeVersionV3, Available: true},
		{Name: TransformationServerDV5HDR10V3, RecipeVersion: TransformationServerDV5HDR10RecipeVersionV3, Available: dv5},
	})
}

func dv5ToneMapCapabilitiesV3() tonemap.Capabilities {
	return tonemap.Capabilities{
		{Mode: tonemap.ModeHardware, Backend: "cuda", Filter: "tonemap_cuda", SourceKinds: []tonemap.SourceKind{tonemap.SourcePQ, tonemap.SourceHLG, tonemap.SourceDolbyVision}},
		{Mode: tonemap.ModeDolbyVisionPQ, Backend: "cuda", Filter: "tonemap_cuda", SourceKinds: []tonemap.SourceKind{tonemap.SourceDolbyVision}},
	}
}

// dv5RequestV3 is a TV without Dolby Vision whose active output shows the
// given ranges, with an HEVC Main 10 decoder that lists no level bound.
func dv5RequestV3(output *HDRCapabilitiesV3) StartRequestV3 {
	req := dv8StripRequestV3(output)
	req.Capabilities.VideoDecode = []VideoDecodeCapabilityV3{{Codec: "hevc", Profiles: []string{"main", "main 10"}, BitDepths: []int{8, 10}, MaxWidth: 3840, MaxHeight: 2160, MaxFrameRate: 60, MaxBitrateKbps: 80_000, Hardware: true}}
	req.Capabilities.HDRDetails = output
	hls := req.ClientPlaybackContext.Deliveries[DeliveryClassHLSV3]
	hls.VideoCodecs = []string{"hevc", "h264"}
	hls.AudioDecodeCodecs = []string{"aac"}
	req.ClientPlaybackContext.Deliveries[DeliveryClassHLSV3] = hls
	return req
}

func planDV5V3(req StartRequestV3, file *models.MediaFile, registry *TransformationRegistryV3, hardware bool) PlannerResultV3 {
	return PlanPlaybackV3(PlannerInputV3{
		Request: req, RequestedFile: file, EffectiveFile: file, AudioTrackIndex: 0,
		Settings: PlannerSettingsV3{TranscodeEnabled: true, Allow4KTranscode: true, AllowHEVCEncoding: true, HardwareToneMapEnabled: hardware},
		Registry: registry, ToneMapCapabilities: dv5ToneMapCapabilitiesV3(),
	})
}

func TestPlanPlaybackV3DV5OnHDR10OutputConvertsToHDR10(t *testing.T) {
	result := planDV5V3(dv5RequestV3(&HDRCapabilitiesV3{HDR10: true}), dv5FixtureV3(), dv5RegistryV3(true), true)
	if result.Plan == nil {
		t.Fatalf("no plan: %s", ExplainPlannerResultV3(result))
	}
	names := planTransformationNamesV3(*result.Plan)
	if !result.DolbyVisionToPQ || result.TargetVideoCodec != transcodeCodecHEVC {
		t.Fatalf("result DolbyVisionToPQ=%v codec=%q transformations %v", result.DolbyVisionToPQ, result.TargetVideoCodec, names)
	}
	if result.ToneMapMode != "" || result.ToneMapPolicy != "" || result.ToneMapRecipeVersion != "" {
		t.Fatalf("a DV5 conversion must carry no tone-map fields: %#v", result)
	}
	if !slices.Contains(names, TransformationServerDV5HDR10V3) || slices.Contains(names, TransformationHDRToSDRToneMapV3) {
		t.Fatalf("transformations = %v", names)
	}
	if result.Plan.EffectiveRecipe.DynamicRange != DynamicRangeHDR10V3 {
		t.Fatalf("effective range = %q, want hdr10", result.Plan.EffectiveRecipe.DynamicRange)
	}
	if !result.Plan.Claims.Video.HDR10 || result.Plan.Claims.Video.DolbyVision {
		t.Fatalf("claims = %#v, want HDR10 only", result.Plan.Claims.Video)
	}
	recipe := FreezeExecutableRecipeV3(result)
	if !recipe.DolbyVisionToPQ || recipe.Version < executableRecipeVersionDolbyVisionPQV3 {
		t.Fatalf("frozen recipe = %#v", recipe)
	}
	if !recipe.ValidFor(*result.Plan) {
		t.Fatalf("frozen recipe %#v invalid for its plan", recipe)
	}
}

func TestPlanPlaybackV3DV5FallsBackToSDRToneMap(t *testing.T) {
	levelBound := dv5RequestV3(&HDRCapabilitiesV3{HDR10: true})
	levelBound.Capabilities.VideoDecode[0].Levels = []int{153}
	tests := []struct {
		name     string
		req      StartRequestV3
		registry *TransformationRegistryV3
	}{
		{name: "SDR output", req: dv5RequestV3(&HDRCapabilitiesV3{}), registry: dv5RegistryV3(true)},
		{name: "executor not advertised", req: dv5RequestV3(&HDRCapabilitiesV3{HDR10: true}), registry: dv5RegistryV3(false)},
		{name: "level-bound decoder", req: levelBound, registry: dv5RegistryV3(true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := planDV5V3(tt.req, dv5FixtureV3(), tt.registry, true)
			if result.Plan == nil {
				t.Fatalf("no plan: %s", ExplainPlannerResultV3(result))
			}
			names := planTransformationNamesV3(*result.Plan)
			if result.DolbyVisionToPQ || slices.Contains(names, TransformationServerDV5HDR10V3) {
				t.Fatalf("DV5 conversion chosen: transformations %v", names)
			}
			if result.ToneMapMode != tonemap.ModeHardware || result.ToneMapSourceKind != tonemap.SourceDolbyVision {
				t.Fatalf("tone map = %q/%q, want hardware/dolby_vision", result.ToneMapMode, result.ToneMapSourceKind)
			}
			if result.Plan.EffectiveRecipe.DynamicRange != DynamicRangeSDRV3 {
				t.Fatalf("effective range = %q, want sdr", result.Plan.EffectiveRecipe.DynamicRange)
			}
		})
	}
}

// The H.264 fallback of a DV5 HDR10 plan stays on the SDR tone-map: only the
// HEVC Main 10 encode carries PQ.
func TestPlanPlaybackV3DV5H264FallbackIsSDR(t *testing.T) {
	input := PlannerInputV3{
		Request: dv5RequestV3(&HDRCapabilitiesV3{HDR10: true}), RequestedFile: dv5FixtureV3(), EffectiveFile: dv5FixtureV3(), AudioTrackIndex: 0,
		Settings: PlannerSettingsV3{TranscodeEnabled: true, Allow4KTranscode: true, AllowHEVCEncoding: true, HardwareToneMapEnabled: true},
		Registry: dv5RegistryV3(true), ToneMapCapabilities: dv5ToneMapCapabilitiesV3(),
	}
	plans, _ := replanChainV3(t, input)
	sawHDR10, sawH264 := false, false
	for _, plan := range plans {
		names := planTransformationNamesV3(plan)
		if slices.Contains(names, TransformationServerDV5HDR10V3) {
			sawHDR10 = true
			if plan.EffectiveRecipe.VideoCodec != transcodeCodecHEVC {
				t.Fatalf("DV5 conversion on codec %q", plan.EffectiveRecipe.VideoCodec)
			}
		}
		if plan.EffectiveRecipe.VideoCodec == transcodeCodecH264 {
			sawH264 = true
			if slices.Contains(names, TransformationServerDV5HDR10V3) || plan.EffectiveRecipe.DynamicRange != DynamicRangeSDRV3 {
				t.Fatalf("H.264 fallback = %v range %q, want SDR tone-map", names, plan.EffectiveRecipe.DynamicRange)
			}
		}
	}
	if !sawHDR10 || !sawH264 {
		t.Fatalf("replan chain HDR10=%v H.264=%v, want both", sawHDR10, sawH264)
	}
}

// A DV5 plan carries no ToneMap fields, so the frozen recipe must refuse one
// whose flag disagrees with the plan.
func TestExecutableRecipeV3DolbyVisionPQValidity(t *testing.T) {
	result := planDV5V3(dv5RequestV3(&HDRCapabilitiesV3{HDR10: true}), dv5FixtureV3(), dv5RegistryV3(true), true)
	if result.Plan == nil || !result.DolbyVisionToPQ {
		t.Fatalf("setup: %s", ExplainPlannerResultV3(result))
	}
	base := FreezeExecutableRecipeV3(result)
	mutations := map[string]func(*ExecutableRecipeV3){
		"old version":      func(r *ExecutableRecipeV3) { r.Version = executableRecipeVersionDolbyVisionPQV3 - 1 },
		"h264 target":      func(r *ExecutableRecipeV3) { r.TargetVideoCodec = transcodeCodecH264 },
		"with tone map":    func(r *ExecutableRecipeV3) { r.ToneMapMode = tonemap.ModeHardware },
		"with burn-in":     func(r *ExecutableRecipeV3) { r.SubtitleBurnIn = true },
		"flag off for DV5": func(r *ExecutableRecipeV3) { r.DolbyVisionToPQ = false },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			recipe := base
			mutate(&recipe)
			if recipe.ValidFor(*result.Plan) {
				t.Fatalf("recipe %#v accepted", recipe)
			}
		})
	}
}
