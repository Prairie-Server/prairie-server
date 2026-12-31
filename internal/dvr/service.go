package dvr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ruleHorizon is how far ahead series rules schedule recordings.
const ruleHorizon = 14 * 24 * time.Hour

// Service schedules recordings, by hand or from series rules.
type Service struct {
	store    Store
	guide    Guide
	recorder *Recorder
	now      func() time.Time
}

// NewService returns a DVR over a store and a guide. The recorder may be nil,
// in which case due recordings fail instead of starting.
func NewService(store Store, guide Guide, recorder *Recorder, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, guide: guide, recorder: recorder, now: now}
}

func (s *Service) requireStore() error {
	if s == nil || s.store == nil {
		return ErrNotConfigured
	}
	return nil
}

func (s *Service) ListRecordings(ctx context.Context, status string, userID int, profileID string, enforceOwner bool) ([]Recording, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	all, err := s.store.ListRecordings(ctx, status)
	if err != nil || !enforceOwner {
		return all, err
	}
	out := make([]Recording, 0, len(all))
	for _, rec := range all {
		if OwnerMatches(rec.UserID, rec.ProfileID, userID, profileID) {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (s *Service) ScheduleRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	if rec.ProgramID != "" {
		program, err := s.guide.Program(ctx, rec.ProgramID)
		if err != nil {
			return nil, err
		}
		if program == nil {
			return nil, ErrNotFound
		}
		rec.ChannelID = program.ChannelID
		rec.Start = program.Start
		rec.Stop = program.Stop
		rec.Title = program.Title
	}
	if rec.ChannelID == "" || rec.Start.IsZero() || rec.Stop.IsZero() {
		return nil, fmt.Errorf("%w: channel_id, start, and stop are required", ErrInvalidArgument)
	}
	channel, err := s.guide.Channel(ctx, rec.ChannelID)
	if err != nil {
		return nil, err
	}
	if channel != nil && channel.Encrypted {
		return nil, ErrChannelEncrypted
	}
	rec.ID = ""
	rec.Path = ""
	rec.LibraryItemID = ""
	rec.LastError = ""
	rec.Status = StatusScheduled
	return s.store.CreateRecording(ctx, rec)
}

func (s *Service) CancelRecording(ctx context.Context, id string, userID int, profileID string, enforceOwner bool) (*Recording, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	if enforceOwner {
		existing, err := s.store.GetRecording(ctx, id)
		if err != nil {
			return nil, err
		}
		if existing == nil || !OwnerMatches(existing.UserID, existing.ProfileID, userID, profileID) {
			return nil, ErrNotFound
		}
	}
	rec, err := s.store.CancelRecording(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotFound
	}
	return rec, nil
}

func (s *Service) ListSeriesRules(ctx context.Context, userID int, profileID string, enforceOwner bool) ([]SeriesRule, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	all, err := s.store.ListSeriesRules(ctx)
	if err != nil || !enforceOwner {
		return all, err
	}
	out := make([]SeriesRule, 0, len(all))
	for _, rule := range all {
		if OwnerMatches(rule.UserID, rule.ProfileID, userID, profileID) {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (s *Service) CreateSeriesRule(ctx context.Context, rule *SeriesRule) (*SeriesRule, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	if rule.SeriesID == "" && rule.ChannelID == nil && strings.TrimSpace(rule.TitleMatch) == "" {
		return nil, fmt.Errorf("%w: series_id, channel_id, or title_match is required", ErrInvalidArgument)
	}
	rule.ID = ""
	return s.store.CreateSeriesRule(ctx, rule)
}

func (s *Service) DeleteSeriesRule(ctx context.Context, id string, userID int, profileID string, enforceOwner bool) error {
	if err := s.requireStore(); err != nil {
		return err
	}
	if enforceOwner {
		existing, err := s.store.GetSeriesRule(ctx, id)
		if err != nil {
			return err
		}
		if existing == nil || !OwnerMatches(existing.UserID, existing.ProfileID, userID, profileID) {
			return ErrNotFound
		}
	}
	return s.store.DeleteSeriesRule(ctx, id)
}

func (s *Service) ApplySeriesRules(ctx context.Context) error {
	if err := s.requireStore(); err != nil {
		return err
	}
	rules, err := s.store.ListSeriesRules(ctx)
	if err != nil {
		return err
	}
	programs, err := s.guide.UpcomingPrograms(ctx, s.now().Add(ruleHorizon))
	if err != nil {
		return err
	}
	existingPairs, err := s.store.ListActiveRecordingPairs(ctx)
	if err != nil {
		return err
	}
	channels, err := s.guide.Channels(ctx)
	if err != nil {
		return err
	}
	encrypted := map[string]bool{}
	for _, ch := range channels {
		encrypted[ch.ID] = ch.Encrypted
	}
	byChannel := map[string][]Program{}
	for _, p := range programs {
		byChannel[p.ChannelID] = append(byChannel[p.ChannelID], p)
	}
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		candidates := programs
		if rule.ChannelID != nil {
			candidates = byChannel[*rule.ChannelID]
		}
		for _, p := range candidates {
			// A simulcast on an encrypted channel must not use up the rule.
			if encrypted[p.ChannelID] || !matchesRule(rule, p) {
				continue
			}
			key := PairKey(p.ID, rule.ID)
			if _, exists := existingPairs[key]; exists {
				continue
			}
			_, err = s.store.CreateRecording(ctx, &Recording{
				ProgramID:    p.ID,
				ChannelID:    p.ChannelID,
				SeriesRuleID: rule.ID,
				UserID:       rule.UserID,
				ProfileID:    rule.ProfileID,
				Status:       StatusScheduled,
				Start:        p.Start,
				Stop:         p.Stop,
				Title:        p.Title,
			})
			if err != nil && !errors.Is(err, ErrAlreadyScheduled) {
				return err
			}
			existingPairs[key] = struct{}{}
		}
	}
	return nil
}

func (s *Service) FailDueRecordings(ctx context.Context) (int, error) {
	if err := s.requireStore(); err != nil {
		return 0, err
	}
	// Kept for tests / fallback when no recorder is attached.
	return s.store.FailDueRecordings(ctx, s.now(), "Live TV recorder is not implemented yet")
}

// ProcessRecordings starts due recordings, finishes elapsed ones, and fails
// orphans that never left scheduled. When no recorder is configured it falls
// back to FailDueRecordings.
func (s *Service) ProcessRecordings(ctx context.Context) (started, completed, failed int, err error) {
	if err := s.requireStore(); err != nil {
		return 0, 0, 0, err
	}
	if s.recorder == nil {
		n, err := s.FailDueRecordings(ctx)
		return 0, 0, n, err
	}
	return s.recorder.Process(ctx)
}

func matchesRule(rule SeriesRule, p Program) bool {
	if rule.NewOnly && !p.IsNew {
		return false
	}
	if rule.ChannelID != nil && *rule.ChannelID != p.ChannelID {
		return false
	}
	if rule.SeriesID != "" && rule.SeriesID != p.SeriesID {
		return false
	}
	if rule.TitleMatch != "" && !strings.Contains(strings.ToLower(p.Title), strings.ToLower(rule.TitleMatch)) {
		return false
	}
	return true
}
