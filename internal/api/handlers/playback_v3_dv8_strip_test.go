package handlers

import (
	"testing"

	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/playback"
)

// A Profile 8.4 or 8.2 base-layer strip runs the same bitstream filter as the
// HDR10 strip, but an untagged base must not be advertised as PQ.
func TestCopyHLSVideoRangeV3DV8BaseLayerStrip(t *testing.T) {
	strip := func(name, dynamicRange string) playback.PlannerResultV3 {
		return playback.PlannerResultV3{
			SubtitleRendition: true,
			Plan: &playback.PlanV3{
				Transformations: []playback.TransformationV3{{Name: name, Executor: playback.ExecutorServerV3}},
				EffectiveRecipe: playback.EffectiveRecipeV3{DynamicRange: dynamicRange},
			},
		}
	}
	tests := []struct {
		name     string
		transfer string
		result   playback.PlannerResultV3
		want     string
	}{
		{"untagged 8.4 base is HLG", "", strip(playback.TransformationServerDV8BaseLayerV3, playback.DynamicRangeHLGV3), playback.HLSVideoRangeHLG},
		{"tagged 8.4 base is HLG", "arib-std-b67", strip(playback.TransformationServerDV8BaseLayerV3, playback.DynamicRangeHLGV3), playback.HLSVideoRangeHLG},
		{"untagged 8.2 base names none", "", strip(playback.TransformationServerDV8BaseLayerV3, playback.DynamicRangeSDRV3), ""},
		{"untagged HDR10 strip stays PQ", "", strip(playback.TransformationServerDV7HDR10V3, playback.DynamicRangeHDR10V3), playback.HLSVideoRangePQ},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := &models.MediaFile{VideoTracks: []models.VideoTrack{{ColorTransfer: tt.transfer}}}
			if got := copyHLSVideoRangeV3(file, tt.result, "copy"); got != tt.want {
				t.Fatalf("copyHLSVideoRangeV3() = %q, want %q", got, tt.want)
			}
		})
	}
}
