package dvr

import "strings"

// seriesOf is the series of an episode's guide id: EP012345670012 and
// EP01234567.0012 are both of EP01234567. Movies and one-offs have none.
func seriesOf(progID string) string {
	const seriesLen = len("EP01234567")
	progID = strings.ToUpper(strings.TrimSpace(progID))
	if len(progID) < seriesLen || (!strings.HasPrefix(progID, "EP") && !strings.HasPrefix(progID, "SH")) {
		return ""
	}
	return progID[:seriesLen]
}
