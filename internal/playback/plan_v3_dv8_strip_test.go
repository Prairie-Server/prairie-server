package playback

import (
	"slices"
	"testing"
)

// dv8StripRegistryV3 offers both server strips, as a current node does.
func dv8StripRegistryV3() *TransformationRegistryV3 {
	return NewTransformationRegistryV3([]TransformationSpecV3{
		{Name: TransformationServerDV7HDR10V3, RecipeVersion: TransformationServerDV7HDR10RecipeVersionV3, Available: true},
		{Name: TransformationServerDV8BaseLayerV3, RecipeVersion: TransformationServerDV8BaseLayerRecipeVersionV3, Available: true},
		{Name: TransformationAudioToAACV3, RecipeVersion: TransformationAudioToAACRecipeVersionV3, Available: true},
		{Name: "video_to_h264", Available: true},
	})
}

// dv8StripRequestV3 is a client whose active output shows the given ranges
// and which makes no Dolby Vision base-layer claim, so the original file is
// not playable and the server must adapt it.
func dv8StripRequestV3(output *HDRCapabilitiesV3) StartRequestV3 {
	req := dv8BaseLayerRequestV3(output)
	direct := req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3]
	direct.ValidatedClaims = nil
	req.ClientPlaybackContext.Deliveries[DeliveryClassOriginalHTTPV3] = direct
	for _, class := range []string{DeliveryClassProgressiveV3, DeliveryClassHLSV3} {
		delivery, ok := req.ClientPlaybackContext.Deliveries[class]
		if !ok {
			continue
		}
		delivery.HDRDetails = output
		req.ClientPlaybackContext.Deliveries[class] = delivery
	}
	return req
}

func dv8StripPlansV3(t *testing.T, compatID int, output *HDRCapabilitiesV3, registry *TransformationRegistryV3) []PlanV3 {
	t.Helper()
	file := dv8BaseLayerFixtureV3(compatID)
	plans, _ := replanChainV3(t, PlannerInputV3{
		Request: dv8StripRequestV3(output), RequestedFile: file, EffectiveFile: file, AudioTrackIndex: 0,
		Settings: PlannerSettingsV3{TranscodeEnabled: true, Allow4KTranscode: true},
		Registry: registry,
	})
	return plans
}

func planTransformationNamesV3(plan PlanV3) []string {
	names := make([]string, 0, len(plan.Transformations))
	for _, transformation := range plan.Transformations {
		names = append(names, transformation.Name)
	}
	return names
}

func anyPlanUsesV3(plans []PlanV3, name string) bool {
	for _, plan := range plans {
		if slices.Contains(planTransformationNamesV3(plan), name) {
			return true
		}
	}
	return false
}

func TestDolbyVisionStripTargetV3(t *testing.T) {
	cases := []struct {
		name      string
		profile   int
		compatID  int
		wantOK    bool
		wantName  string
		wantRange string
	}{
		{"profile 7", 7, 6, true, TransformationServerDV7HDR10V3, DynamicRangeHDR10V3},
		{"profile 8.1", 8, 1, true, TransformationServerDV7HDR10V3, DynamicRangeHDR10V3},
		{"profile 8.4", 8, 4, true, TransformationServerDV8BaseLayerV3, DynamicRangeHLGV3},
		{"profile 8.2", 8, 2, true, TransformationServerDV8BaseLayerV3, DynamicRangeSDRV3},
		{"profile 8 unknown id", 8, 0, false, "", ""},
		{"profile 8 reserved id", 8, 6, false, "", ""},
		{"profile 5", 5, 0, false, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := SourceDescriptorV3{DynamicRange: DynamicRangeDolbyVisionV3, DVProfile: tc.profile, DVBLCompatID: tc.compatID}
			target, ok := dolbyVisionStripTargetV3(source)
			if ok != tc.wantOK || target.Name != tc.wantName || target.Range != tc.wantRange {
				t.Fatalf("target = %#v, %v; want %s/%s, %v", target, ok, tc.wantName, tc.wantRange, tc.wantOK)
			}
		})
	}
	if _, ok := dolbyVisionStripTargetV3(SourceDescriptorV3{DynamicRange: DynamicRangeHDR10V3, DVProfile: 8, DVBLCompatID: 4}); ok {
		t.Fatal("a non-Dolby Vision source must not take a strip")
	}
}

func TestIsServerDVStripTransformationV3(t *testing.T) {
	for name, want := range map[string]bool{
		TransformationServerDV7HDR10V3:     true,
		TransformationServerDV8BaseLayerV3: true,
		TransformationServerDV7DV81V3:      false,
		TransformationAudioToAACV3:         false,
	} {
		if got := IsServerDVStripTransformationV3(name); got != want {
			t.Fatalf("IsServerDVStripTransformationV3(%q) = %v, want %v", name, got, want)
		}
	}
}

// Profile 8.4 on an HLG output without Dolby Vision: the server removes the
// RPUs and copies the HLG base layer instead of tone-mapping an encode.
func TestPlanPlaybackV3DV84StripsToHLGBaseLayer(t *testing.T) {
	plans := dv8StripPlansV3(t, 4, &HDRCapabilitiesV3{HLG: true}, dv8StripRegistryV3())
	if len(plans) == 0 {
		t.Fatal("no plan for Profile 8.4 on an HLG output")
	}
	plan := plans[0]
	if plan.Delivery != DeliveryRemuxProgressiveV3 && plan.Delivery != DeliveryRemuxHLSV3 {
		t.Fatalf("first plan delivery = %q, want a copy remux; transformations %v", plan.Delivery, planTransformationNamesV3(plan))
	}
	if !slices.Contains(planTransformationNamesV3(plan), TransformationServerDV8BaseLayerV3) {
		t.Fatalf("first plan transformations = %v, want %s", planTransformationNamesV3(plan), TransformationServerDV8BaseLayerV3)
	}
	if plan.EffectiveRecipe.DynamicRange != DynamicRangeHLGV3 {
		t.Fatalf("effective range = %q, want hlg", plan.EffectiveRecipe.DynamicRange)
	}
	if !plan.Claims.Video.HLG || plan.Claims.Video.HDR10 || plan.Claims.Video.DolbyVision {
		t.Fatalf("claims = %#v, want HLG only", plan.Claims.Video)
	}
	for _, transformation := range plan.Transformations {
		if transformation.Name == TransformationServerDV8BaseLayerV3 && !slices.Equal(transformation.ValidatedClaims, DV8BaseLayerClaimsV3()) {
			t.Fatalf("strip claims = %v", transformation.ValidatedClaims)
		}
	}
	if anyPlanUsesV3(plans, TransformationServerDV7HDR10V3) {
		t.Fatal("Profile 8.4 must never take the HDR10 strip")
	}
}

// Profile 8.2 has an SDR base layer, which every output shows.
func TestPlanPlaybackV3DV82StripsToSDRBaseLayer(t *testing.T) {
	plans := dv8StripPlansV3(t, 2, nil, dv8StripRegistryV3())
	if len(plans) == 0 || !slices.Contains(planTransformationNamesV3(plans[0]), TransformationServerDV8BaseLayerV3) {
		t.Fatalf("first plan does not strip to the SDR base layer: %d plans", len(plans))
	}
	plan := plans[0]
	if plan.EffectiveRecipe.DynamicRange != DynamicRangeSDRV3 || plan.Claims.Video.HLG || plan.Claims.Video.HDR10 || plan.Claims.Video.DolbyVision {
		t.Fatalf("range %q claims %#v, want plain SDR", plan.EffectiveRecipe.DynamicRange, plan.Claims.Video)
	}
}

// An HLG base layer on an output without HLG is not stripped: copying it
// would present HLG the display cannot show.
func TestPlanPlaybackV3DV84WithoutHLGOutputIsNotStripped(t *testing.T) {
	plans := dv8StripPlansV3(t, 4, &HDRCapabilitiesV3{HDR10: true}, dv8StripRegistryV3())
	if anyPlanUsesV3(plans, TransformationServerDV8BaseLayerV3) || anyPlanUsesV3(plans, TransformationServerDV7HDR10V3) {
		t.Fatal("Profile 8.4 was stripped for an output without HLG")
	}
}

// A node that predates the base-layer strip does not advertise it, so the
// planner does not offer it.
func TestPlanPlaybackV3DV84StripNeedsAdvertisedExecutor(t *testing.T) {
	older := NewTransformationRegistryV3([]TransformationSpecV3{
		{Name: TransformationServerDV7HDR10V3, RecipeVersion: TransformationServerDV7HDR10RecipeVersionV3, Available: true},
		{Name: TransformationAudioToAACV3, RecipeVersion: TransformationAudioToAACRecipeVersionV3, Available: true},
		{Name: "video_to_h264", Available: true},
	})
	plans := dv8StripPlansV3(t, 4, &HDRCapabilitiesV3{HLG: true}, older)
	if anyPlanUsesV3(plans, TransformationServerDV8BaseLayerV3) || anyPlanUsesV3(plans, TransformationServerDV7HDR10V3) {
		t.Fatal("strip offered without an executor that advertises it")
	}
}

// Profile 8.1 keeps the HDR10 strip and its HDR10 claims.
func TestPlanPlaybackV3DV81KeepsHDR10Strip(t *testing.T) {
	plans := dv8StripPlansV3(t, 1, &HDRCapabilitiesV3{HDR10: true}, dv8StripRegistryV3())
	if len(plans) == 0 || !slices.Contains(planTransformationNamesV3(plans[0]), TransformationServerDV7HDR10V3) {
		t.Fatalf("Profile 8.1 lost the HDR10 strip: %d plans", len(plans))
	}
	if plans[0].EffectiveRecipe.DynamicRange != DynamicRangeHDR10V3 || !plans[0].Claims.Video.HDR10 {
		t.Fatalf("range %q claims %#v", plans[0].EffectiveRecipe.DynamicRange, plans[0].Claims.Video)
	}
	if anyPlanUsesV3(plans, TransformationServerDV8BaseLayerV3) {
		t.Fatal("Profile 8.1 took the base-layer strip")
	}
}

// A Dolby Vision output gets the file untouched.
func TestPlanPlaybackV3DV84OnDolbyVisionOutputIsUntouched(t *testing.T) {
	plans := dv8StripPlansV3(t, 4, &HDRCapabilitiesV3{HDR10: true, HLG: true, DolbyVisionProfiles: []int{8}}, dv8StripRegistryV3())
	if len(plans) == 0 {
		t.Fatal("no plan for a Dolby Vision output")
	}
	if names := planTransformationNamesV3(plans[0]); len(names) != 0 {
		t.Fatalf("first plan transforms the video: %v", names)
	}
	if plans[0].EffectiveRecipe.DynamicRange != DynamicRangeDolbyVisionV3 {
		t.Fatalf("first plan range = %q, want dolby_vision", plans[0].EffectiveRecipe.DynamicRange)
	}
}
