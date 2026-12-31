package ingest

import (
	"context"
	"testing"

	"github.com/prairie-server/prairie-server/internal/livetv"
)

func TestAStoredLineupIsReadAsTheDevicesOwn(t *testing.T) {
	stored := []StoredTunerChannel{
		{Number: "5.1", Name: "KXAS", URL: "http://192.0.2.10:5004/auto/v5.1", VideoCodec: "MPEG2", AudioCodec: "AC3"},
		{Number: "8.1", Name: "Locked", URL: "http://192.0.2.10:5004/auto/v8.1", Encrypted: true},
		{Number: "9.1", Name: "Elsewhere", URL: "http://198.51.100.7:5004/auto/v9.1"},
		{Number: "11.1", Name: "No address"},
	}
	lineup, err := StoredTunerLineup(context.Background(), "http://192.0.2.10", stored)
	if err != nil {
		t.Fatal(err)
	}
	if len(lineup.Channels) != 2 {
		t.Fatalf("channels %+v", lineup.Channels)
	}
	open, locked := lineup.Channels[0], lineup.Channels[1]
	if open.Key != livetv.BoundKey("5.1") || open.KeyMethod != livetv.KeyTuner || open.Name != "KXAS" || open.Unsupported != "" {
		t.Errorf("open channel %+v", open)
	}
	if locked.Unsupported == "" {
		t.Error("an encrypted channel was taken for a playable one")
	}
	if lineup.Rejected[livetv.RejectOtherHost] != 1 || lineup.Rejected[livetv.RejectNoAddress] != 1 {
		t.Errorf("rejected %v", lineup.Rejected)
	}
}

func TestAStoredLineupNeedsAnAddress(t *testing.T) {
	if _, err := StoredTunerLineup(context.Background(), "", nil); err == nil {
		t.Error("a tuner without an address gave a lineup")
	}
}
