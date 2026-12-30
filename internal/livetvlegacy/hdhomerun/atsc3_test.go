package hdhomerun

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The shape firmware 20261223 returns for ATSC 3.0 channels: a protected one is
// flagged DRM and has no URL.
func TestFetchLineupReadsCodecsAndDRM(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"GuideNumber":"133.1","GuideName":"OPEN","VideoCodec":"HEVC","AudioCodec":"AC4","HD":1,"URL":"http://192.0.2.10:5004/auto/v133.1"},
			{"GuideNumber":"104.1","GuideName":"LOCKED","VideoCodec":"HEVC","AudioCodec":"AC4","HD":1,"DRM":1}
		]`))
	}))
	defer srv.Close()

	lineup, err := NewClient(srv.Client()).FetchLineup(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchLineup: %v", err)
	}
	if len(lineup) != 2 {
		t.Fatalf("lineup = %+v, want both channels", lineup)
	}
	if open := lineup[0]; open.DRM || open.VideoCodec != "HEVC" || open.AudioCodec != "AC4" {
		t.Errorf("open = %+v", open)
	}
	if locked := lineup[1]; !locked.DRM || locked.URL != "" {
		t.Errorf("locked = %+v", locked)
	}
}
