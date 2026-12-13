package picturecheck

import (
	"math"
	"strings"
	"testing"
)

func TestParseEndProbe(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		wantLast    float64
		wantEncoder string
	}{
		{
			name: "matroska tag and start offset",
			output: `{"packets":[{"pts_time":"96.500000"},{"pts_time":"97.000000"},{"pts_time":"96.958000"}],
				"streams":[{"tags":{"ENCODER":"Lavc61.19.101 av1_nvenc","DURATION":"00:01:40.000000000"}}],
				"format":{"start_time":"0.500000"}}`,
			wantLast:    96.5,
			wantEncoder: "Lavc61.19.101 av1_nvenc",
		},
		{
			name:        "mp4 tag without a start time",
			output:      `{"packets":[{"pts_time":"38.000000"}],"streams":[{"tags":{"encoder":" libx265 "}}],"format":{}}`,
			wantLast:    38,
			wantEncoder: "libx265",
		},
		{
			name:     "no packets and no tags",
			output:   `{"packets":[],"streams":[{}],"format":{"start_time":"0.000000"}}`,
			wantLast: math.NaN(),
		},
		{
			name:     "packets without a time",
			output:   `{"packets":[{"pts_time":"N/A"},{}],"streams":[],"format":{"start_time":"N/A"}}`,
			wantLast: math.NaN(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseEndProbe([]byte(tt.output))
			if err != nil {
				t.Fatalf("parseEndProbe: %v", err)
			}
			if math.IsNaN(tt.wantLast) != math.IsNaN(got.LastSeconds) ||
				(!math.IsNaN(tt.wantLast) && math.Abs(got.LastSeconds-tt.wantLast) > 1e-9) {
				t.Errorf("LastSeconds = %v, want %v", got.LastSeconds, tt.wantLast)
			}
			if got.Encoder != tt.wantEncoder {
				t.Errorf("Encoder = %q, want %q", got.Encoder, tt.wantEncoder)
			}
		})
	}
	if _, err := parseEndProbe([]byte("not json")); err == nil {
		t.Error("parseEndProbe accepted output that is not JSON")
	}
}

func TestEndProbeTruncated(t *testing.T) {
	tests := []struct {
		name     string
		last     float64
		duration float64
		want     bool
	}{
		{"reaches the end", 5300, 5400, false},
		{"last packet before the probe point", 5100, 5400, false},
		{"cut at a third", 2000, 5400, true},
		{"short clip within the minimum gap", 80, 100, false},
		{"short clip cut early", 38, 100, true},
		{"no packet read", math.NaN(), 5400, false},
		{"unknown duration", 10, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (endProbe{LastSeconds: tt.last}).truncated(tt.duration); got != tt.want {
				t.Errorf("truncated(%v) with last %v = %v, want %v", tt.duration, tt.last, got, tt.want)
			}
		})
	}
}

func TestEncoderHint(t *testing.T) {
	tests := map[string]string{
		"":                        "",
		"Lavc61.19.101 av1_nvenc": "encoder Lavc61.19.101 av1_nvenc (hardware)",
		"Lavc60 hevc_qsv":         "encoder Lavc60 hevc_qsv (hardware)",
		"Lavc61.3.100 libsvtav1":  "encoder Lavc61.3.100 libsvtav1",
	}
	for encoder, want := range tests {
		if got := encoderHint(encoder); got != want {
			t.Errorf("encoderHint(%q) = %q, want %q", encoder, got, want)
		}
	}
}

func TestTruncateDetail(t *testing.T) {
	if got := truncateDetail("a\n  b\tc"); got != "a b c" {
		t.Errorf("truncateDetail joined lines as %q", got)
	}
	long := strings.Repeat("é", maxDetailLength)
	got := truncateDetail(long)
	if len(got) > maxDetailLength+len("…") {
		t.Errorf("truncateDetail left %d bytes", len(got))
	}
	for i, r := range got {
		if r == '�' {
			t.Fatalf("truncateDetail split a rune at byte %d", i)
		}
	}
}

func TestFormatClock(t *testing.T) {
	for seconds, want := range map[float64]string{0: "0:00:00", 2000: "0:33:20", 5400: "1:30:00", -3: "0:00:00"} {
		if got := formatClock(seconds); got != want {
			t.Errorf("formatClock(%v) = %q, want %q", seconds, got, want)
		}
	}
}
