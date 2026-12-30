package livetvlegacy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/hdhomerun"
)

func TestSourceCodecsForTranslatesTunerNames(t *testing.T) {
	cases := []struct {
		video, audio string
		want         SourceCodecs
	}{
		{"", "", BroadcastSourceCodecs},
		{"MPEG2", "AC3", SourceCodecs{Video: "mpeg2video", Audio: "ac3", Channels: 6}},
		{"H264", "AC3", SourceCodecs{Video: "h264", Audio: "ac3", Channels: 6}},
		{"HEVC", "AC4", SourceCodecs{Video: "hevc", Audio: "ac4", Channels: 6}},
	}
	for _, tc := range cases {
		if got := sourceCodecsFor(Channel{VideoCodec: tc.video, AudioCodec: tc.audio}); got != tc.want {
			t.Errorf("sourceCodecsFor(%q, %q) = %+v, want %+v", tc.video, tc.audio, got, tc.want)
		}
	}
}

// Neither ATSC 3.0 codec survives a copy into MPEG-TS segments for every client
// that says it decodes them, and a client that says nothing must not get the
// copy that MPEG-2 channels get.
func TestPlanLiveStreamAlwaysEncodesATSC3(t *testing.T) {
	source := SourceCodecs{Video: "hevc", Audio: "ac4", Channels: 6}
	for name, caps := range map[string]ClientCapabilities{
		"undeclared": {},
		"browser":    {CodecsVideo: []string{"h264"}, CodecsAudio: []string{"aac"}},
		"claims both": {
			CodecsVideo: []string{"hevc", "h264"}, CodecsAudio: []string{"ac4", "aac"},
			AudioPassthroughCodecs: []string{"ac4"},
		},
	} {
		plan := PlanLiveStream(caps, source)
		if plan.VideoCodec != "h264" || plan.AudioCodec != "aac" || plan.AudioChannels < 2 {
			t.Errorf("%s: plan = %+v, want h264/aac", name, plan)
		}
	}
}

func TestSettingsForceCopyStillEncodesAC4(t *testing.T) {
	source := SourceCodecs{Video: "hevc", Audio: "ac4", Channels: 6}
	plan := TranscodeSettings{PlayMethod: PlayMethodCopy}.applyTo(PlanLiveStream(ClientCapabilities{}, source), source)
	if plan.VideoCodec != "copy" || plan.AudioCodec != "aac" || plan.AudioChannels != 2 {
		t.Fatalf("plan = %+v, want copied video with stereo aac", plan)
	}
}

func TestTunerRefusal811IsEncrypted(t *testing.T) {
	if err := tunerRefusalError(503, "811 Content Protection Required"); !errors.Is(err, ErrChannelEncrypted) {
		t.Fatalf("811 = %v, want ErrChannelEncrypted", err)
	}
}

func TestMatchExistingChannels(t *testing.T) {
	index := func(channels ...Channel) map[string]Channel {
		m := map[string]Channel{}
		for _, ch := range channels {
			m[channelKey(ch.Number, ch.Callsign, ch.StreamURL)] = ch
		}
		return m
	}
	open := Channel{ID: "a", Number: "104.1", Callsign: "TEST", StreamURL: "http://t/v104.1"}
	locked := Channel{ID: "a", Number: "104.1", Callsign: "TEST"}
	moved := Channel{ID: "a", Number: "104.1", Callsign: "TEST", StreamURL: "http://t/other"}

	cases := []struct {
		name     string
		existing map[string]Channel
		incoming []Channel
		want     []string // matched row ID per incoming channel; "" = new
	}{
		{"unchanged", index(open), []Channel{open}, []string{"a"}},
		{"becomes encrypted", index(open), []Channel{locked}, []string{"a"}},
		{"becomes clear", index(locked), []Channel{open}, []string{"a"}},
		{"different url is a new channel", index(open), []Channel{moved}, []string{""}},
		{"row is claimed once", index(open), []Channel{open, locked}, []string{"a", ""}},
	}
	for _, tc := range cases {
		matches := matchExistingChannels(tc.existing, tc.incoming)
		for i, want := range tc.want {
			got := ""
			if key, ok := matches[i]; ok {
				got = tc.existing[key].ID
			}
			if got != want {
				t.Errorf("%s: incoming %d matched %q, want %q", tc.name, i, got, want)
			}
		}
	}
}

func TestScanTunerCarriesCodecsAndEncryption(t *testing.T) {
	store := newMemoryStore()
	store.tuners["t1"] = Tuner{ID: "t1", Type: TunerTypeHDHomeRun, DeviceID: "d1", BaseURL: "http://192.0.2.10", TunerCount: 4, Status: "ready"}
	svc := NewServiceWithStore(store)
	svc.hdhr = fakeHDHRClient{lineup: func(context.Context, string) ([]hdhomerun.LineupChannel, error) {
		return []hdhomerun.LineupChannel{
			{GuideNumber: "133.1", GuideName: "OPEN", URL: "http://192.0.2.10/auto/v133.1", VideoCodec: "HEVC", AudioCodec: "AC4"},
			{GuideNumber: "104.1", GuideName: "LOCKED", VideoCodec: "HEVC", AudioCodec: "AC4", DRM: true},
		}, nil
	}}
	if err := svc.ScanTuner(context.Background(), "t1"); err != nil {
		t.Fatalf("ScanTuner: %v", err)
	}
	byNumber := map[string]Channel{}
	for _, ch := range store.channels {
		byNumber[ch.Number] = ch
	}
	if ch := byNumber["133.1"]; ch.Encrypted || ch.VideoCodec != "HEVC" || ch.AudioCodec != "AC4" {
		t.Errorf("open channel = %+v", ch)
	}
	if ch := byNumber["104.1"]; !ch.Encrypted {
		t.Errorf("locked channel = %+v, want encrypted", ch)
	}
}

type capturingBridge struct {
	stubPlaybackBridge
	req *LiveStreamRequest
}

func (b capturingBridge) StartLiveStream(ctx context.Context, req LiveStreamRequest) (string, string, error) {
	*b.req = req
	return b.stubPlaybackBridge.StartLiveStream(ctx, req)
}

func TestEncryptedChannelIsRefusedWithoutClaimingATuner(t *testing.T) {
	store := newMemoryStore()
	store.tuners["t1"] = Tuner{ID: "t1", Type: TunerTypeHDHomeRun, DeviceID: "d1", TunerCount: 2, Status: "ready"}
	store.channels["locked"] = Channel{ID: "locked", TunerID: "t1", Enabled: true, Encrypted: true}
	store.channels["open"] = Channel{ID: "open", TunerID: "t1", Enabled: true, StreamURL: "http://hdhr/auto/v133.1", VideoCodec: "HEVC", AudioCodec: "AC4"}
	var req LiveStreamRequest
	svc := NewServiceWithStore(store)
	svc.SetPlaybackBridge(capturingBridge{req: &req})
	ctx := context.Background()

	if _, err := svc.StartChannelSession(ctx, "locked", 1, "p", ClientCapabilities{}); !errors.Is(err, ErrChannelEncrypted) {
		t.Fatalf("session = %v, want ErrChannelEncrypted", err)
	}
	if len(store.sessions) != 0 {
		t.Fatalf("a refused channel claimed a tuner: %+v", store.sessions)
	}
	now := time.Now()
	_, err := svc.ScheduleRecording(ctx, &Recording{ChannelID: "locked", Title: "x", Start: now, Stop: now.Add(time.Hour)})
	if !errors.Is(err, ErrChannelEncrypted) {
		t.Fatalf("recording = %v, want ErrChannelEncrypted", err)
	}

	if _, err := svc.StartChannelSession(ctx, "open", 1, "p", ClientCapabilities{}); err != nil {
		t.Fatalf("open channel: %v", err)
	}
	if req.Source.Video != "hevc" || req.Source.Audio != "ac4" || req.Plan.VideoCodec != "h264" || req.Plan.AudioCodec != "aac" {
		t.Fatalf("bridge request = %+v", req)
	}
}

// The same episode airing on the encrypted and the open signal must be recorded
// from the open one.
func TestApplySeriesRulesSkipsEncryptedSimulcast(t *testing.T) {
	store := newMemoryStore()
	now := time.Now().UTC()
	store.channels["locked"] = Channel{ID: "locked", TunerID: "t1", Enabled: true, Encrypted: true}
	store.channels["open"] = Channel{ID: "open", TunerID: "t1", Enabled: true, StreamURL: "http://hdhr/auto/v4.1"}
	for _, id := range []string{"locked", "open"} {
		store.programs[id] = Program{ID: id, ChannelID: id, Title: "News", SeriesID: "news", Start: now.Add(time.Hour), Stop: now.Add(2 * time.Hour)}
	}
	store.rules["r1"] = SeriesRule{ID: "r1", UserID: 1, ProfileID: "p", SeriesID: "news", TitleMatch: "News", Enabled: true}
	if err := NewServiceWithStore(store).ApplySeriesRules(context.Background()); err != nil {
		t.Fatalf("ApplySeriesRules: %v", err)
	}
	if len(store.recordings) != 1 {
		t.Fatalf("recordings = %+v, want exactly the open channel", store.recordings)
	}
	for _, rec := range store.recordings {
		if rec.ChannelID != "open" {
			t.Fatalf("recorded %q, want the open channel", rec.ChannelID)
		}
	}
}

// A rescan that finds a channel newly encrypted must end its viewers' sessions,
// and only theirs.
func TestScanTunerEndsSessionsOnNewlyEncryptedChannel(t *testing.T) {
	store := newMemoryStore()
	store.tuners["t1"] = Tuner{ID: "t1", Type: TunerTypeHDHomeRun, DeviceID: "d1", BaseURL: "http://192.0.2.10", TunerCount: 4, Status: "ready"}
	locked := false
	svc := NewServiceWithStore(store)
	svc.hdhr = fakeHDHRClient{lineup: func(context.Context, string) ([]hdhomerun.LineupChannel, error) {
		turning := hdhomerun.LineupChannel{GuideNumber: "104.1", GuideName: "TURNING", URL: "http://192.0.2.10/auto/v104.1"}
		if locked {
			turning.URL, turning.DRM = "", true
		}
		return []hdhomerun.LineupChannel{turning, {GuideNumber: "133.1", GuideName: "OPEN", URL: "http://192.0.2.10/auto/v133.1"}}, nil
	}}
	var stopped []string
	svc.SetPlaybackBridge(failingStopBridge{onStop: func(id string) { stopped = append(stopped, id) }})
	ctx := context.Background()
	if err := svc.ScanTuner(ctx, "t1"); err != nil {
		t.Fatalf("ScanTuner: %v", err)
	}
	for id, ch := range store.channels {
		store.sessions[ch.Number] = LiveSession{ID: ch.Number, ChannelID: id, TunerID: "t1", Status: "active", PlaybackSessionID: "play-" + ch.Number}
	}

	locked = true
	if err := svc.ScanTuner(ctx, "t1"); err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if got := store.sessions["104.1"].Status; got != "released" {
		t.Errorf("session on the encrypted channel is %q, want released", got)
	}
	if got := store.sessions["133.1"].Status; got != "active" {
		t.Errorf("session on the open channel is %q, want active", got)
	}
	if len(stopped) != 1 || stopped[0] != "play-104.1" {
		t.Errorf("stopped bridges = %v, want only play-104.1", stopped)
	}
}
