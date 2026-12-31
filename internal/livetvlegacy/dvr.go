package livetvlegacy

import (
	"context"
	"time"

	"github.com/prairie-server/prairie-server/internal/dvr"
)

// SetRecorder attaches the FFmpeg DVR recorder used by ProcessRecordings.
func (s *Service) SetRecorder(recorder *Recorder) {
	s.recorder = recorder
}

// recordings returns the DVR over this service's store, guide and recorder. It
// is nil, and answers ErrNotConfigured, when there is no store.
func (s *Service) recordings() *dvr.Service {
	if s.requireStore() != nil {
		return nil
	}
	var recorder *dvr.Recorder
	if s.recorder != nil {
		recorder = s.recorder.inner
	}
	return dvr.NewService(s.store, storeGuide{s.store}, recorder, s.now)
}

func (s *Service) ListRecordings(ctx context.Context, status string, userID int, profileID string, enforceOwner bool) ([]Recording, error) {
	return s.recordings().ListRecordings(ctx, status, userID, profileID, enforceOwner)
}

func (s *Service) ScheduleRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	return s.recordings().ScheduleRecording(ctx, rec)
}

func (s *Service) CancelRecording(ctx context.Context, id string, userID int, profileID string, enforceOwner bool) (*Recording, error) {
	return s.recordings().CancelRecording(ctx, id, userID, profileID, enforceOwner)
}

func (s *Service) ListSeriesRules(ctx context.Context, userID int, profileID string, enforceOwner bool) ([]SeriesRule, error) {
	return s.recordings().ListSeriesRules(ctx, userID, profileID, enforceOwner)
}

func (s *Service) CreateSeriesRule(ctx context.Context, rule *SeriesRule) (*SeriesRule, error) {
	return s.recordings().CreateSeriesRule(ctx, rule)
}

func (s *Service) DeleteSeriesRule(ctx context.Context, id string, userID int, profileID string, enforceOwner bool) error {
	return s.recordings().DeleteSeriesRule(ctx, id, userID, profileID, enforceOwner)
}

func (s *Service) ApplySeriesRules(ctx context.Context) error {
	return s.recordings().ApplySeriesRules(ctx)
}

func (s *Service) FailDueRecordings(ctx context.Context) (int, error) {
	return s.recordings().FailDueRecordings(ctx)
}

// ProcessRecordings starts due recordings, finishes elapsed ones, and fails
// orphans that never left scheduled. When no recorder is configured it falls
// back to FailDueRecordings.
func (s *Service) ProcessRecordings(ctx context.Context) (started, completed, failed int, err error) {
	return s.recordings().ProcessRecordings(ctx)
}

// storeGuide shows the DVR the guide and channels in this package's store.
type storeGuide struct {
	store Store
}

func (g storeGuide) Program(ctx context.Context, id string) (*dvr.Program, error) {
	program, err := g.store.GetProgram(ctx, id)
	if err != nil || program == nil {
		return nil, err
	}
	out := dvrProgram(*program)
	return &out, nil
}

func (g storeGuide) UpcomingPrograms(ctx context.Context, until time.Time) ([]dvr.Program, error) {
	programs, err := g.store.ListUpcomingPrograms(ctx, until)
	if err != nil {
		return nil, err
	}
	out := make([]dvr.Program, 0, len(programs))
	for _, program := range programs {
		out = append(out, dvrProgram(program))
	}
	return out, nil
}

func (g storeGuide) Channel(ctx context.Context, id string) (*dvr.Channel, error) {
	channel, err := g.store.GetChannel(ctx, id)
	if err != nil || channel == nil {
		return nil, err
	}
	return &dvr.Channel{ID: channel.ID, Encrypted: channel.Encrypted}, nil
}

func (g storeGuide) Channels(ctx context.Context) ([]dvr.Channel, error) {
	channels, err := g.store.ListChannels(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]dvr.Channel, 0, len(channels))
	for _, channel := range channels {
		out = append(out, dvr.Channel{ID: channel.ID, Encrypted: channel.Encrypted})
	}
	return out, nil
}

func dvrProgram(p Program) dvr.Program {
	return dvr.Program{
		ID:        p.ID,
		ChannelID: p.ChannelID,
		SeriesID:  p.SeriesID,
		Title:     p.Title,
		Start:     p.Start,
		Stop:      p.Stop,
		IsNew:     p.IsNew,
	}
}
