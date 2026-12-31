package hub

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/prairie-server/prairie-server/internal/livetv"
)

// record joins a channel to record it. mayEnd nil lets any channel end for it.
func (h *household) record(t *testing.T, session, channel string, mayEnd func(channelID string, sessionIDs []string) bool) error {
	t.Helper()
	req := livetv.JoinRequest{SessionID: session, ChannelID: channel, SourceID: h.source, UserID: alice, Recording: true}
	if mayEnd != nil {
		req.MayEnd = func(_ context.Context, channelID string, sessionIDs []string) bool {
			return mayEnd(channelID, sessionIDs)
		}
	}
	_, err := h.hub.Join(t.Context(), req)
	return err
}

func wantSourceFull(t *testing.T, err error) {
	t.Helper()
	if limit, ok := errors.AsType[*livetv.LimitError](err); !ok || limit.Scope != livetv.LimitSource {
		t.Fatalf("error %v, want a full source", err)
	}
}

// TestARecordingTakesAViewersConnection: on a full source a recording ends the
// lowest channel, even one watched on a reserved stream, once it says it may.
func TestARecordingTakesAViewersConnection(t *testing.T) {
	h := newHousehold(t, 1, map[int]livetv.Allowance{bob: {Reserved: 1, Priority: 100}})
	h.mustWatch(t, bob, "bob-tv", "news")

	may := false
	var asked []string
	ask := func(channelID string, sessionIDs []string) bool {
		asked = append([]string{channelID}, sessionIDs...)
		return may
	}
	wantSourceFull(t, h.record(t, "rec", "film", ask))
	if want := []string{"news", "bob-tv"}; !slices.Equal(asked, want) {
		t.Errorf("asked about %v, want %v", asked, want)
	}
	h.wantNobodyEnded(t)
	h.wantPlaying(t, "news")

	may = true
	if err := h.record(t, "rec", "film", ask); err != nil {
		t.Fatal(err)
	}
	h.wantEnded(t, livetv.EndOutranked, "bob-tv")
	h.wantPlaying(t, "film")
}

// TestARecordingAsksAgainForWhoeverJoined: somebody who starts watching while
// the start asks is asked about too, before their channel ends.
func TestARecordingAsksAgainForWhoeverJoined(t *testing.T) {
	h := newHousehold(t, 1, map[int]livetv.Allowance{bob: {Priority: 100}, carol: {Priority: 100}})
	h.mustWatch(t, bob, "bob-tv", "news")

	var asked [][]string
	wantSourceFull(t, h.record(t, "rec", "film", func(_ string, sessionIDs []string) bool {
		asked = append(asked, sessionIDs)
		if len(asked) == 1 {
			h.mustWatch(t, carol, "carol-tv", "news")
			return true
		}
		return false
	}))
	if len(asked) != 2 || !slices.Equal(asked[1], []string{"bob-tv", "carol-tv"}) {
		t.Errorf("asked about %v, want bob alone and then both", asked)
	}
	h.wantNobodyEnded(t)
	h.wantPlaying(t, "news")
}

// TestARecordingIsNeverEnded: neither a viewer nor another recording takes a
// recording's connection, and it is not offered as one to stop.
func TestARecordingIsNeverEnded(t *testing.T) {
	h := newHousehold(t, 1, map[int]livetv.Allowance{bob: {Reserved: 1, Priority: 100}})
	if err := h.record(t, "rec", "film", nil); err != nil {
		t.Fatal(err)
	}
	_, err := h.watch(t, bob, "bob-tv", "news")
	wantSourceFull(t, err)
	wantSourceFull(t, h.record(t, "rec-2", "match", func(string, []string) bool {
		t.Error("asked to end another recording")
		return true
	}))
	h.wantNobodyEnded(t)
	h.wantPlaying(t, "film")
	if first := h.hub.Standings(t.Context()).First; len(first) != 0 {
		t.Errorf("first to stop %+v, want none", first)
	}
}

// TestARecordingSharesItsChannel: a viewer of the recorded channel needs no
// connection of their own, and the channel is as safe as its recording.
func TestARecordingSharesItsChannel(t *testing.T) {
	h := newHousehold(t, 1, map[int]livetv.Allowance{bob: {}, carol: {Reserved: 1}})
	h.mustWatch(t, bob, "bob-tv", "film")
	if err := h.record(t, "rec", "film", nil); err != nil {
		t.Fatal(err)
	}
	_, err := h.watch(t, carol, "carol-tv", "news")
	wantSourceFull(t, err)
	h.wantNobodyEnded(t)

	// Sessions are matched to the session service's records, which hold none for
	// a recording.
	if got := h.hub.Attached(); !slices.Equal(got, []string{"bob-tv"}) {
		t.Errorf("attached %v, want the viewer alone", got)
	}

	// Without its recording the channel ranks as its viewer does again.
	if err := h.hub.Abandon(t.Context(), "rec"); err != nil {
		t.Fatal(err)
	}
	h.mustWatch(t, carol, "carol-tv", "news")
	h.wantEnded(t, livetv.EndOutranked, "bob-tv")
}

// TestARecordingTakesNoReservedStream: a recording is no player of the account
// that asked for it, so the account keeps its reserved streams for watching.
func TestARecordingTakesNoReservedStream(t *testing.T) {
	h := newHousehold(t, 2, map[int]livetv.Allowance{alice: {Reserved: 1}, bob: {}})
	if err := h.record(t, "rec", "film", nil); err != nil {
		t.Fatal(err)
	}
	h.mustWatch(t, bob, "bob-tv", "news")
	h.mustWatch(t, alice, "alice-tv", "match")
	h.wantEnded(t, livetv.EndOutranked, "bob-tv")
	h.wantPlaying(t, "film", "match")
}
