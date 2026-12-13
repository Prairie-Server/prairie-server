package picturecheck

import (
	"strings"
	"testing"

	"github.com/prairie-server/prairie-server/internal/mediasample"
)

func chromaFrame(uMin, uAvg, uMax, vMin, vAvg, vMax float32) mediasample.FrameStats {
	return mediasample.FrameStats{
		UMin: uMin, UAvg: uAvg, UMax: uMax,
		VMin: vMin, VAvg: vAvg, VMax: vMax,
		Chroma: true,
	}
}

func TestClassify(t *testing.T) {
	green := chromaFrame(0, 0.4, 1, 0, 0.6, 1)
	magenta := chromaFrame(250, 254, 255, 251, 253, 255)
	normal := chromaFrame(90, 126.9, 170, 100, 128.2, 160)
	blackAndWhite := chromaFrame(127, 128, 129, 127, 128, 129)
	noChroma := mediasample.FrameStats{}
	black := blackAndWhite
	black.PBlack, black.YAvg = []uint8{100}, 16
	nearlyBlack := black
	nearlyBlack.PBlack = []uint8{blackCoverage - 1}
	lit := normal
	lit.PBlack = []uint8{3}
	greenBlack := green
	greenBlack.PBlack = []uint8{100}

	tests := []struct {
		name   string
		frames []mediasample.FrameStats
		issue  Issue
		tint   string
	}{
		{name: "no frames"},
		{name: "normal", frames: []mediasample.FrameStats{normal, normal, normal}},
		{name: "black and white film", frames: []mediasample.FrameStats{blackAndWhite, blackAndWhite, blackAndWhite}},
		{name: "green", frames: []mediasample.FrameStats{green, green, green}, issue: IssueFlatChroma, tint: "green"},
		{name: "magenta", frames: []mediasample.FrameStats{magenta, magenta, magenta}, issue: IssueFlatChroma, tint: "magenta"},
		{name: "majority green", frames: []mediasample.FrameStats{green, normal, green}, issue: IssueFlatChroma, tint: "green"},
		{name: "one green frame of three", frames: []mediasample.FrameStats{green, normal, normal}},
		{name: "half green is not a majority", frames: []mediasample.FrameStats{green, normal}},
		{name: "frames without chroma are ignored", frames: []mediasample.FrameStats{green, noChroma, noChroma}, issue: IssueFlatChroma, tint: "green"},
		{name: "no chroma at all", frames: []mediasample.FrameStats{noChroma, noChroma}},
		{name: "flat plane near neutral is not tinted", frames: []mediasample.FrameStats{chromaFrame(110, 112, 114, 140, 142, 144)}},
		{name: "one plane flat and far, other spread", frames: []mediasample.FrameStats{chromaFrame(0, 1, 2, 60, 128, 200)}},
		{name: "black", frames: []mediasample.FrameStats{black, black, black}, issue: IssueBlack},
		{name: "black where measured", frames: []mediasample.FrameStats{black, noChroma, black}, issue: IssueBlack},
		{name: "one black frame is not enough", frames: []mediasample.FrameStats{black, noChroma}},
		{name: "a dark scene among lit ones", frames: []mediasample.FrameStats{black, lit, black}},
		{name: "nearly black is not black", frames: []mediasample.FrameStats{black, nearlyBlack, black}},
		{name: "flat chroma wins over black", frames: []mediasample.FrameStats{greenBlack, greenBlack}, issue: IssueFlatChroma, tint: "green"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			issue, detail := Classify(test.frames)
			if issue != test.issue {
				t.Fatalf("issue = %q, want %q (detail %q)", issue, test.issue, detail)
			}
			if test.tint != "" && !strings.HasPrefix(detail, test.tint+":") {
				t.Fatalf("detail = %q, want it to start with %q", detail, test.tint)
			}
			if test.issue == "" && detail != "" {
				t.Fatalf("detail = %q for a file with no issue", detail)
			}
		})
	}
}
