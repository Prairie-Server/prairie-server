package dvr

import "testing"

func TestSeriesOfAGuideID(t *testing.T) {
	for id, want := range map[string]string{
		"EP012345670012":  "EP01234567",
		"EP01234567.0012": "EP01234567",
		" sh012345670000": "SH01234567",
		"MV012345670000":  "",
		"EP0123":          "",
		"":                "",
	} {
		if got := seriesOf(id); got != want {
			t.Errorf("seriesOf(%q) = %q, want %q", id, got, want)
		}
	}
}
