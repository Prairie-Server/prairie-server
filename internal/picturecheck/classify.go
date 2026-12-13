// Package picturecheck finds video files whose picture is broken in a way a
// viewer would notice at once, such as a picture that plays as solid green
// because its chroma planes were zeroed by a bad encode.
package picturecheck

import (
	"fmt"
	"math"

	"github.com/prairie-server/prairie-server/internal/mediasample"
)

// Issue names a picture problem. An empty Issue means the sampled frames
// looked normal.
type Issue string

const (
	// IssueFlatChroma is a picture whose chroma planes hold one value far
	// from neutral in every sampled frame, so it plays as a solid green or
	// magenta tint. A black and white film sits at neutral and is not flagged.
	IssueFlatChroma Issue = "flat_chroma"
	// IssueBlack is a picture that is black at every sampled point, as when
	// an encode wrote no picture at all. Fades and dark scenes do not cover
	// every sample point of a film.
	IssueBlack Issue = "black"
	// IssueTruncated is a file whose video ends well before its stated
	// duration, as a copy or download cut short leaves it: it plays, then
	// stops or jumps to the end.
	IssueTruncated Issue = "truncated"
	// IssueUnreadable is a file ffmpeg cannot demux or decode at all, or
	// that has no video stream to decode.
	IssueUnreadable Issue = "unreadable"
)

const (
	// neutralChroma is the chroma value of a grey pixel in the 8-bit picture
	// the stats graph measures, whatever the source's depth.
	neutralChroma = 128
	// flatChromaSpread is the widest a chroma plane's min-to-max range may be
	// and still count as flat. Real pictures, even dark or desaturated ones,
	// spread far wider across a frame.
	flatChromaSpread = 6
	// flatChromaOffset is how far from neutral a flat plane's average must sit
	// to count as tinted. Zeroed planes average near 0 (green) and saturated
	// ones near 255 (magenta).
	flatChromaOffset = 40
	// blackLuma is the luma level at or below which the stats graph counts a
	// pixel as black; it is the loose black threshold credits detection uses.
	blackLuma = 32
	// blackCoverage is the share of a frame's pixels, in percent, that must be
	// black for the frame to count as black.
	blackCoverage = 98
	// minBlackFrames is how many frames must carry black statistics before a
	// file can be called black.
	minBlackFrames = 2
)

// Classify inspects the stats of sampled frames. A file has flat chroma when
// more than half of the frames that carried chroma statistics are flat;
// frames without them are ignored. Otherwise it is black when at least
// minBlackFrames frames carried black statistics and every one of them is
// black. detail describes the finding for an administrator.
func Classify(frames []mediasample.FrameStats) (issue Issue, detail string) {
	if issue, detail := classifyChroma(frames); issue != "" {
		return issue, detail
	}
	return classifyBlack(frames)
}

func classifyChroma(frames []mediasample.FrameStats) (issue Issue, detail string) {
	var readable, flat int
	var uSum, vSum float64
	for _, frame := range frames {
		if !frame.Chroma {
			continue
		}
		readable++
		if isFlatChroma(frame) {
			flat++
			uSum += float64(frame.UAvg)
			vSum += float64(frame.VAvg)
		}
	}
	if readable == 0 || flat*2 <= readable {
		return "", ""
	}
	uAvg, vAvg := uSum/float64(flat), vSum/float64(flat)
	tint := "magenta"
	if (uAvg+vAvg)/2 < neutralChroma {
		tint = "green"
	}
	return IssueFlatChroma, fmt.Sprintf("%s: %d/%d sampled frames have flat chroma (U avg %.1f, V avg %.1f)",
		tint, flat, readable, uAvg, vAvg)
}

func isFlatChroma(frame mediasample.FrameStats) bool {
	if frame.UMax-frame.UMin > flatChromaSpread || frame.VMax-frame.VMin > flatChromaSpread {
		return false
	}
	return math.Abs(float64(frame.UAvg)-neutralChroma) > flatChromaOffset ||
		math.Abs(float64(frame.VAvg)-neutralChroma) > flatChromaOffset
}

func classifyBlack(frames []mediasample.FrameStats) (issue Issue, detail string) {
	var measured int
	var lumaSum float64
	for _, frame := range frames {
		if len(frame.PBlack) != 1 {
			continue
		}
		measured++
		if frame.PBlack[0] < blackCoverage {
			return "", ""
		}
		lumaSum += float64(frame.YAvg)
	}
	if measured < minBlackFrames {
		return "", ""
	}
	return IssueBlack, fmt.Sprintf("%d/%d sampled frames are black (luma avg %.1f)",
		measured, measured, lumaSum/float64(measured))
}
