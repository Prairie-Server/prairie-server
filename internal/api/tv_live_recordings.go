package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prairie-server/prairie-server/internal/access"
	"github.com/prairie-server/prairie-server/internal/config"
	"github.com/prairie-server/prairie-server/internal/dvr"
	"github.com/prairie-server/prairie-server/internal/dvr/hubcapture"
	"github.com/prairie-server/prairie-server/internal/livetv"
)

// The recordings part of the live core: a pass every few seconds starts the
// recordings that are due and finishes those that are over, on the server
// that runs live channels. The pictures come from the hub, so a recording and
// the viewers of its channel share one tuner.
func init() {
	registerLiveTVPart(liveTVPart{Name: "recordings", Build: buildLiveTVRecordings, Start: startLiveTVRecordings, Close: closeLiveTVRecordings})
}

const (
	// recordingPassEvery is well inside hubcapture's lead, so that a
	// recording has all of it to get a tuner.
	recordingPassEvery = 15 * time.Second
	// recordingRulesEvery is how often the series rules look at the guide.
	recordingRulesEvery = 10 * time.Minute
)

type liveRecordingsPart struct {
	store *dvr.LiveStore
	guide *dvr.LiveGuide
	root  string

	// Set by Start.
	recorder *dvr.Recorder
	stop     context.CancelFunc
	done     chan struct{}
}

func buildLiveTVRecordings(deps Dependencies, core *liveTV) error {
	if deps.DB == nil {
		return nil
	}
	p := &core.recordingsPart
	p.store, p.guide, p.root = dvr.NewLiveStore(deps.DB), dvr.NewLiveGuide(deps.DB), config.DefaultLiveTVDVRPath
	if cfg := deps.CurrentConfig(); cfg != nil && cfg.LiveTV.DVRPath != "" {
		p.root = cfg.LiveTV.DVRPath
	}
	return nil
}

func startLiveTVRecordings(ctx context.Context, core *liveTV) error {
	p := &core.recordingsPart
	hub := core.hubPart
	if p.store == nil || hub == nil || hub.hub == nil || hub.sessions == nil || core.Access == nil || core.viewers == nil {
		return nil
	}
	capturer := ownedCapturer{
		AppendingCapturer: hubcapture.New(hubcapture.Config{
			Hub:      hub.hub,
			Ready:    core.ownsLease,
			SourceOf: p.guide.SourceOf,
			Warn: func(ctx context.Context, sessionIDs []string, at time.Time) {
				hub.sessions.WarnEnding(ctx, sessionIDs, at)
			},
			Logger: slog.Default(),
		}),
		scopes: core.viewers,
		access: core.Access,
	}
	p.recorder = dvr.NewRecorder(p.store, capturer, p.root, time.Now)
	passes := recordingPasses{
		service: dvr.NewService(p.store, p.guide, p.recorder, time.Now),
		mayRun: func(ctx context.Context) (bool, error) {
			if !core.ownsLease() {
				return false, nil
			}
			return core.LiveEnabled(ctx)
		},
	}
	running, stop := context.WithCancel(ctx)
	p.stop, p.done = stop, make(chan struct{})
	go func() {
		defer close(p.done)
		passes.run(running)
	}()
	return nil
}

// closeLiveTVRecordings leaves running recordings to the next start, which
// goes on with them.
func closeLiveTVRecordings(ctx context.Context, core *liveTV) error {
	p := &core.recordingsPart
	if p.stop == nil {
		return nil
	}
	p.stop()
	select {
	case <-p.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return p.recorder.Close(ctx)
}

type recordingService interface {
	ApplySeriesRules(ctx context.Context) error
	ProcessRecordings(ctx context.Context) (started, completed, failed int, err error)
}

// recordingPasses runs the recordings while mayRun says that live channels
// are on and play on this server.
type recordingPasses struct {
	service recordingService
	mayRun  func(ctx context.Context) (bool, error)
	// rulesAt is when the series rules are next looked at.
	rulesAt time.Time
}

func (p *recordingPasses) run(ctx context.Context) {
	ticks := time.NewTicker(recordingPassEvery)
	defer ticks.Stop()
	for {
		p.pass(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
	}
}

func (p *recordingPasses) pass(ctx context.Context, now time.Time) {
	may, err := p.mayRun(ctx)
	if err != nil {
		p.warn(ctx, "live tv: whether recordings may run is not known; the next pass tries again", err)
		return
	}
	if !may {
		return
	}
	if !now.Before(p.rulesAt) {
		if err := p.service.ApplySeriesRules(ctx); err != nil {
			p.warn(ctx, "live tv: the recording rules were not applied; the next pass tries again", err)
		} else {
			p.rulesAt = now.Add(recordingRulesEvery)
		}
	}
	started, completed, failed, err := p.service.ProcessRecordings(ctx)
	if err != nil {
		p.warn(ctx, "live tv: a recording pass failed; the next one tries again", err)
	}
	if started+completed+failed > 0 {
		slog.InfoContext(ctx, "live tv: recordings", "started", started, "completed", completed, "failed", failed)
	}
}

func (*recordingPasses) warn(ctx context.Context, message string, err error) {
	if ctx.Err() == nil {
		slog.WarnContext(ctx, message, "error", err)
	}
}

// errRecordingNotAllowed is what a refused recording shows as its reason.
var errRecordingNotAllowed = errors.New("this profile can't watch the channel, so it can't record it")

type recordingScopes interface {
	Resolve(ctx context.Context, input access.ResolveInput) (access.Scope, error)
}

type recordingAccess interface {
	LiveAccess(ctx context.Context, scope access.Scope, channelID string, at time.Time) (livetv.LiveAccess, error)
}

// ownedCapturer records a channel only for a profile that may watch it when
// the program starts. A recording takes none of the account's streams.
type ownedCapturer struct {
	dvr.AppendingCapturer
	scopes recordingScopes
	access recordingAccess
}

func (c ownedCapturer) Start(ctx context.Context, req dvr.CaptureRequest) (dvr.Capture, func(), error) {
	if req.UserID == 0 {
		// The account is gone, and with it the right to watch.
		return nil, nil, errRecordingNotAllowed
	}
	scope, err := c.scopes.Resolve(ctx, access.ResolveInput{UserID: req.UserID, ProfileID: req.ProfileID, SkipPINVerification: true})
	if errors.Is(err, access.ErrProfileNotFound) {
		return nil, nil, errRecordingNotAllowed
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: who the recording is for: %w", dvr.ErrNotReady, err)
	}
	if _, err := c.access.LiveAccess(ctx, scope, req.ChannelID, req.StartAt); errors.Is(err, livetv.ErrNotFound) {
		return nil, nil, errRecordingNotAllowed
	} else if err != nil {
		return nil, nil, fmt.Errorf("%w: whether the profile may watch the channel: %w", dvr.ErrNotReady, err)
	}
	return c.AppendingCapturer.Start(ctx, req)
}
