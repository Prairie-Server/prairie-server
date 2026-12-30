package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestUserAgentFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		info Info
		want string
	}{
		{"unavailable build", Info{Display: "ignored"}, "Prairie/dev"},
		{"revision", Info{Available: true, Display: "ce6a0f53"}, "Prairie/ce6a0f53"},
		{"dirty keeps plus", Info{Available: true, Display: "ce6a0f53+dirty"}, "Prairie/ce6a0f53+dirty"},
		{"invalid characters dropped", Info{Available: true, Display: "ab cd\"é/9"}, "Prairie/abcd9"},
		{"nothing left", Info{Available: true, Display: "é é"}, "Prairie/dev"},
	}
	for _, c := range cases {
		if got := userAgentFor(c.info); got != c.want {
			t.Errorf("%s: userAgentFor = %q, want %q", c.name, got, c.want)
		}
	}
	if UserAgent() == "" {
		t.Error("UserAgent is empty")
	}
}

func TestParseBuildNumber(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]uint64{"411": 411, " 7 ": 7, "": 0, "x": 0, "-1": 0} {
		if got := parseBuildNumber(in); got != want {
			t.Errorf("parseBuildNumber(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestResolveReadsVCSSettings(t *testing.T) {
	t.Parallel()
	settings := []debug.BuildSetting{
		{Key: "vcs.revision", Value: " b4c5aae18aa653725ac697b29a05eac797576008 "},
		{Key: "vcs.time", Value: "2026-12-01T00:00:00Z"},
		{Key: "vcs.modified", Value: "true"},
		{Key: "GOOS", Value: "linux"},
	}
	got := resolve(settings, "fallback", false, "")
	if got.Revision != "b4c5aae18aa653725ac697b29a05eac797576008" || !got.Dirty || got.Display != "b4c5aae1+dirty" || got.VCSTime != "2026-12-01T00:00:00Z" {
		t.Errorf("resolve from settings = %+v", got)
	}
	got = resolve(nil, "feedface12345678", false, "")
	if got.Revision != "feedface12345678" || got.Display != "feedface" {
		t.Errorf("resolve fallback = %+v", got)
	}
	got = resolve(settings, "", false, "1.2.3")
	if got.Display != "1.2.3+dirty" {
		t.Errorf("resolve with version = %+v", got)
	}
}
