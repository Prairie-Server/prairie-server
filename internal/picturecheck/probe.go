package picturecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/fspath"
	"github.com/prairie-server/prairie-server/internal/processmetrics"
)

const (
	// endProbeShare is the share of the stated duration the end probe seeks
	// to. The demuxer lands on the keyframe before it, or on the last one in
	// the file when the file was cut short.
	endProbeShare = 0.97
	// endProbePackets is how many video packets the end probe reads.
	endProbePackets = 3
	// endProbeTimeout bounds the end probe; it reads one seek's worth of data.
	endProbeTimeout = 30 * time.Second
	// truncatedMinGapSeconds and truncatedMinGapShare set how far before the
	// probe point the video may end before the file counts as truncated: the
	// larger of the two, so a long keyframe interval is never mistaken for a
	// missing end.
	truncatedMinGapSeconds = 30
	truncatedMinGapShare   = 0.05
)

// endProbe is what ffprobe read at the end of a file.
type endProbe struct {
	// LastSeconds is the latest video packet time read, from the start of
	// the file, or NaN when no packet was read.
	LastSeconds float64
	// Encoder is the video stream's encoder tag, such as
	// "Lavc61.19.101 av1_nvenc", or empty.
	Encoder string
}

// truncated reports whether the video ends well before durationSeconds.
// A probe that read no packet says nothing.
func (p endProbe) truncated(durationSeconds float64) bool {
	if math.IsNaN(p.LastSeconds) || durationSeconds <= 0 {
		return false
	}
	at := durationSeconds * endProbeShare
	gap := math.Max(truncatedMinGapSeconds, durationSeconds*truncatedMinGapShare)
	return p.LastSeconds < at-gap
}

// hardwareEncoders are encoder name parts that mark a hardware encoder.
var hardwareEncoders = []string{"nvenc", "_qsv", "_vaapi", "_amf", "videotoolbox", "_mediacodec", "_v4l2m2m"}

// encoderHint describes the encoder that wrote a file, for the detail of an
// issue, or is empty when the file names none.
func encoderHint(encoder string) string {
	if encoder == "" {
		return ""
	}
	lower := strings.ToLower(encoder)
	for _, part := range hardwareEncoders {
		if strings.Contains(lower, part) {
			return "encoder " + encoder + " (hardware)"
		}
	}
	return "encoder " + encoder
}

// probeEnd reads the first video stream's encoder tag and a few video
// packets near the end of the file with ffprobe.
func probeEnd(ctx context.Context, ffprobePath, path string, durationSeconds float64) (endProbe, error) {
	probeCtx, cancel := context.WithTimeout(ctx, endProbeTimeout)
	defer cancel()
	at := strconv.FormatFloat(durationSeconds*endProbeShare, 'f', 3, 64)
	cmd := fspath.CommandContext(probeCtx, ffprobePath,
		"-v", "error",
		"-select_streams", "v:0",
		"-read_intervals", at+"%+#"+strconv.Itoa(endProbePackets),
		"-show_entries", "format=start_time:stream_tags=encoder:packet=pts_time",
		"-print_format", "json",
		path,
	)
	cmd.WaitDelay = 5 * time.Second
	output, err := cmd.Output()
	processmetrics.Record(processmetrics.Probe, cmd.ProcessState, err, probeCtx.Err())
	if err != nil {
		return endProbe{}, fmt.Errorf("ffprobe end of %s: %w", path, err)
	}
	return parseEndProbe(output)
}

type endProbeOutput struct {
	Format struct {
		StartTime string `json:"start_time"`
	} `json:"format"`
	Streams []struct {
		Tags map[string]string `json:"tags"`
	} `json:"streams"`
	Packets []struct {
		PTSTime string `json:"pts_time"`
	} `json:"packets"`
}

func parseEndProbe(output []byte) (endProbe, error) {
	var parsed endProbeOutput
	if err := json.Unmarshal(output, &parsed); err != nil {
		return endProbe{}, fmt.Errorf("parsing ffprobe end output: %w", err)
	}
	probe := endProbe{LastSeconds: math.NaN()}
	start, err := strconv.ParseFloat(parsed.Format.StartTime, 64)
	if err != nil || math.IsNaN(start) || math.IsInf(start, 0) {
		start = 0
	}
	for _, packet := range parsed.Packets {
		seconds, err := strconv.ParseFloat(packet.PTSTime, 64)
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
			continue
		}
		seconds -= start
		if math.IsNaN(probe.LastSeconds) || seconds > probe.LastSeconds {
			probe.LastSeconds = seconds
		}
	}
	if len(parsed.Streams) > 0 {
		for key, value := range parsed.Streams[0].Tags {
			if strings.EqualFold(key, "encoder") {
				probe.Encoder = strings.TrimSpace(value)
				break
			}
		}
	}
	return probe, nil
}
