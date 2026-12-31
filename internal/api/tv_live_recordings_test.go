package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/access"
	"github.com/prairie-server/prairie-server/internal/dvr"
	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetv/livetvfake"
)

var errRecordingTest = errors.New("the database is away")

type recordingScopesFake struct{ err error }

func (f recordingScopesFake) Resolve(_ context.Context, input access.ResolveInput) (access.Scope, error) {
	return access.Scope{UserID: input.UserID, ProfileID: input.ProfileID}, f.err
}

type recordingAccessFails struct{}

func (recordingAccessFails) LiveAccess(context.Context, access.Scope, string, time.Time) (livetv.LiveAccess, error) {
	return livetv.LiveAccess{}, errRecordingTest
}

type recordingCapturerFake struct {
	dvr.AppendingCapturer
	started int
}

func (c *recordingCapturerFake) Start(context.Context, dvr.CaptureRequest) (dvr.Capture, func(), error) {
	c.started++
	return nil, func() {}, nil
}

func TestARecordingNeedsItsOwnersAccess(t *testing.T) {
	admitted := livetvfake.Access{{UserID: 7, ProfileID: "kid"}: {"news": livetv.LiveAccess{}}}
	for name, tc := range map[string]struct {
		req    dvr.CaptureRequest
		scopes recordingScopesFake
		access recordingAccess
		want   error
	}{
		"allowed":        {req: dvr.CaptureRequest{UserID: 7, ProfileID: "kid", ChannelID: "news"}, access: admitted},
		"other channel":  {req: dvr.CaptureRequest{UserID: 7, ProfileID: "kid", ChannelID: "late"}, access: admitted, want: errRecordingNotAllowed},
		"account gone":   {req: dvr.CaptureRequest{ChannelID: "news"}, access: admitted, want: errRecordingNotAllowed},
		"profile gone":   {req: dvr.CaptureRequest{UserID: 7, ChannelID: "news"}, scopes: recordingScopesFake{access.ErrProfileNotFound}, access: admitted, want: errRecordingNotAllowed},
		"scope unknown":  {req: dvr.CaptureRequest{UserID: 7, ChannelID: "news"}, scopes: recordingScopesFake{errRecordingTest}, access: admitted, want: dvr.ErrNotReady},
		"access unknown": {req: dvr.CaptureRequest{UserID: 7, ChannelID: "news"}, access: recordingAccessFails{}, want: dvr.ErrNotReady},
	} {
		t.Run(name, func(t *testing.T) {
			inner := &recordingCapturerFake{}
			_, _, err := ownedCapturer{AppendingCapturer: inner, scopes: tc.scopes, access: tc.access}.Start(t.Context(), tc.req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if allowed := inner.started == 1; allowed != (tc.want == nil) {
				t.Fatalf("captures started = %d", inner.started)
			}
		})
	}
}

type recordingServiceFake struct {
	rules, passes int
	rulesErr      error
}

func (f *recordingServiceFake) ApplySeriesRules(context.Context) error {
	f.rules++
	return f.rulesErr
}

func (f *recordingServiceFake) ProcessRecordings(context.Context) (int, int, int, error) {
	f.passes++
	return 0, 0, 0, nil
}

func TestRecordingPassesRunWhereLiveChannelsPlay(t *testing.T) {
	service := &recordingServiceFake{rulesErr: errRecordingTest}
	may, mayErr := false, error(nil)
	passes := recordingPasses{service: service, mayRun: func(context.Context) (bool, error) { return may, mayErr }}
	now := time.Date(2030, 1, 2, 20, 0, 0, 0, time.UTC)
	want := func(rules, count int) {
		t.Helper()
		passes.pass(t.Context(), now)
		if service.rules != rules || service.passes != count {
			t.Fatalf("rules %d, passes %d, want %d, %d", service.rules, service.passes, rules, count)
		}
	}
	want(0, 0)
	may, mayErr = true, errRecordingTest
	want(0, 0)
	mayErr = nil
	want(1, 1) // rules that fail stop no recording and are tried again
	service.rulesErr = nil
	want(2, 2)
	want(2, 3)
	now = now.Add(recordingRulesEvery)
	want(3, 4)
}

func TestRecordingsStayOffWithoutADatabase(t *testing.T) {
	core := &liveTV{}
	if err := buildLiveTVRecordings(Dependencies{}, core); err != nil {
		t.Fatal(err)
	}
	if err := startLiveTVRecordings(t.Context(), core); err != nil {
		t.Fatal(err)
	}
	if err := closeLiveTVRecordings(t.Context(), core); err != nil {
		t.Fatal(err)
	}
}
