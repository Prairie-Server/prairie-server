// Package autofetch downloads the subtitles a video lacks from the configured
// subtitle providers, without anyone asking: a scheduled pass works through the
// library, and a playback puts its own file at the front of the line.
package autofetch

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/prairie-server/prairie-server/internal/subtitles"
)

// ErrNotConfigured means the server has no subtitle service or no provider.
var ErrNotConfigured = errors.New("no subtitle provider is configured")

const (
	// SettingEnabled turns automatic downloads on.
	SettingEnabled = "subtitles.auto_download"
	// SettingLanguages lists the languages every video should have.
	SettingLanguages = "subtitles.auto_download_languages"
	// SettingTranscribe makes a subtitle from the audio when no provider has one.
	SettingTranscribe = "subtitles.auto_transcribe"

	defaultLanguages = "en"

	// runLimit caps the searches of one scheduled pass, and searchPause spaces
	// them, so a big library doesn't exhaust the providers' allowances.
	runLimit    = 200
	searchPause = time.Second
	// maxConsecutiveFailures ends a pass whose providers have stopped
	// answering, such as after a daily allowance runs out.
	maxConsecutiveFailures = 5
	// maxDownloadTries is how many results are tried for one file.
	maxDownloadTries = 3
	// transcribeLimit caps the transcriptions one scheduled pass queues.
	transcribeLimit = 20

	fetchTimeout = 2 * time.Minute
	// claimLease outlasts fetchTimeout, so a claim is only ever taken over
	// from a server that died.
	claimLease  = 5 * time.Minute
	failedRetry = 24 * time.Hour

	// playbackSlots and playbackQueue bound the searches playbacks start.
	playbackSlots = 2
	playbackQueue = 32
)

// Wanted is one subtitle a file lacks.
type Wanted struct {
	FileID   int
	Language string
}

// Found is what the providers returned for one file.
type Found struct {
	Results []subtitles.SubtitleResult
	// Target is the file's own episode; it is zero for a movie.
	Target subtitles.DownloadTarget
	// Incomplete means at least one provider failed to answer.
	Incomplete bool
	// AllFailed means none answered.
	AllFailed bool
}

// Finder searches the providers and stores what is chosen.
type Finder interface {
	SubtitleProvidersConfigured() bool
	FindSubtitles(ctx context.Context, fileID int, language string) (Found, error)
	AddSubtitle(ctx context.Context, req subtitles.DownloadRequest) error
}

// Outcome is how one search ended.
type Outcome string

const (
	OutcomeDownloaded Outcome = "downloaded"
	OutcomeNotFound   Outcome = "not_found"
	// OutcomeFailed says nothing about whether a subtitle exists.
	OutcomeFailed Outcome = "failed"
)

// Store tracks which subtitles are missing and when each was last searched.
type Store interface {
	// Due lists missing subtitles whose next search has come.
	Due(ctx context.Context, languages []string, limit int) ([]Wanted, error)
	// MissingFrom lists the languages one file lacks.
	MissingFrom(ctx context.Context, fileID int, languages []string) ([]Wanted, error)
	// Claim reserves a search. It refuses one that another server holds, that
	// was downloaded before, or that isn't due; playing brings a search
	// forward.
	Claim(ctx context.Context, wanted Wanted, playing bool, lease time.Duration) (bool, error)
	// Finish records the outcome and schedules the next search.
	Finish(ctx context.Context, wanted Wanted, outcome Outcome) error
	// Release gives up a claim whose search was cut short.
	Release(ctx context.Context, wanted Wanted) error
	// Untranscribed lists missing subtitles that no provider had, whose file
	// has audio in that language and wasn't transcribed yet. A fileID of 0
	// means every file.
	Untranscribed(ctx context.Context, languages []string, fileID, limit int) ([]Wanted, error)
}

// Transcriber makes subtitles from a file's audio.
type Transcriber interface {
	TranscribeEnabled() bool
	// TranscribeMissing queues a transcription. It returns false when the file
	// has no audio in the language. A playing file goes ahead of the rest.
	TranscribeMissing(ctx context.Context, fileID int, language string, playing bool) (bool, error)
}

// Settings reads server settings.
type Settings interface {
	Get(ctx context.Context, key string) (string, error)
}

// Result counts one scheduled pass.
type Result struct {
	Disabled   bool `json:"disabled,omitempty"`
	Searched   int  `json:"searched"`
	Downloaded int  `json:"downloaded"`
	NotFound   int  `json:"not_found"`
	Failed     int  `json:"failed"`
	// Transcribing counts the transcriptions queued.
	Transcribing int `json:"transcribing"`
	// Stopped means the providers stopped answering and the pass ended early.
	Stopped bool `json:"stopped,omitempty"`
}

// Service finds and downloads missing subtitles.
type Service struct {
	store    Store
	finder   Finder
	settings Settings
	pause    time.Duration
	queue    chan struct{}
	slots    chan struct{}

	mu          sync.RWMutex
	transcriber Transcriber
}

// NewService builds a Service.
func NewService(store Store, finder Finder, settings Settings) *Service {
	return &Service{
		store: store, finder: finder, settings: settings, pause: searchPause,
		queue: make(chan struct{}, playbackQueue),
		slots: make(chan struct{}, playbackSlots),
	}
}

// SetTranscriber connects the fallback for subtitles no provider has.
func (s *Service) SetTranscriber(transcriber Transcriber) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transcriber = transcriber
}

// transcribe queues transcriptions for what the providers didn't have.
func (s *Service) transcribe(ctx context.Context, languages []string, fileID int) (int, error) {
	s.mu.RLock()
	transcriber := s.transcriber
	s.mu.RUnlock()
	if transcriber == nil || !transcriber.TranscribeEnabled() {
		return 0, nil
	}
	if on, err := s.settings.Get(ctx, SettingTranscribe); err != nil || on != "true" {
		return 0, nil //nolint:nilerr // An unreadable setting counts as off, as in languages.
	}
	missing, err := s.store.Untranscribed(ctx, languages, fileID, transcribeLimit)
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, wanted := range missing {
		ok, err := transcriber.TranscribeMissing(ctx, wanted.FileID, wanted.Language, fileID > 0)
		if err != nil {
			return queued, err
		}
		if ok {
			queued++
		}
	}
	return queued, nil
}

// languages returns the wanted languages, or none when the feature is off.
func (s *Service) languages(ctx context.Context) []string {
	enabled, err := s.settings.Get(ctx, SettingEnabled)
	if err != nil || enabled != "true" {
		return nil
	}
	value, err := s.settings.Get(ctx, SettingLanguages)
	if err != nil || value == "" {
		value = defaultLanguages
	}
	return parseLanguages(value)
}

// Run searches for the subtitles that are due, queues transcriptions for those
// no provider has, and reports what it did.
func (s *Service) Run(ctx context.Context, progress func(done, total int)) (Result, error) {
	languages := s.languages(ctx)
	if len(languages) == 0 {
		return Result{Disabled: true}, nil
	}
	if !s.finder.SubtitleProvidersConfigured() {
		return Result{}, ErrNotConfigured
	}
	result, err := s.searchDue(ctx, languages, progress)
	if err != nil {
		return result, err
	}
	result.Transcribing, err = s.transcribe(ctx, languages, 0)
	return result, err
}

func (s *Service) searchDue(ctx context.Context, languages []string, progress func(done, total int)) (Result, error) {
	due, err := s.store.Due(ctx, languages, runLimit)
	if err != nil {
		return Result{}, err
	}
	var result Result
	failures := 0
	for i, wanted := range due {
		if progress != nil {
			progress(i, len(due))
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(s.pause):
			}
		}
		outcome, searched, err := s.fetch(ctx, wanted, false)
		if err != nil {
			return result, err
		}
		if !searched {
			continue
		}
		result.Searched++
		switch outcome {
		case OutcomeDownloaded:
			result.Downloaded++
		case OutcomeNotFound:
			result.NotFound++
		case OutcomeFailed:
			result.Failed++
			if failures++; failures >= maxConsecutiveFailures {
				result.Stopped = true
				return result, nil
			}
			continue
		}
		failures = 0
	}
	return result, nil
}

// PlaybackStarted searches in the background for the subtitles a playing file
// lacks. Past playbackQueue waiting files it leaves the rest to the scheduled
// pass.
func (s *Service) PlaybackStarted(ctx context.Context, fileID int) {
	if fileID <= 0 {
		return
	}
	select {
	case s.queue <- struct{}{}:
	default:
		return
	}
	// The download is worth finishing even if the viewer stops.
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer func() { <-s.queue }()
		s.slots <- struct{}{}
		defer func() { <-s.slots }()
		if err := s.fetchPlaying(ctx, fileID); err != nil {
			slog.WarnContext(ctx, "automatic subtitle download failed", "component", "subtitles", "media_file_id", fileID, "error", err)
		}
	}()
}

func (s *Service) fetchPlaying(ctx context.Context, fileID int) error {
	languages := s.languages(ctx)
	if len(languages) == 0 || !s.finder.SubtitleProvidersConfigured() {
		return nil
	}
	missing, err := s.store.MissingFrom(ctx, fileID, languages)
	if err != nil {
		return err
	}
	for _, wanted := range missing {
		if _, _, err := s.fetch(ctx, wanted, true); err != nil {
			return err
		}
	}
	_, err = s.transcribe(ctx, languages, fileID)
	return err
}

// fetch searches for one subtitle and downloads the best match. searched is
// false when the search wasn't this server's to do. The error is a database
// failure or the caller's cancellation; provider trouble is OutcomeFailed.
func (s *Service) fetch(ctx context.Context, wanted Wanted, playing bool) (outcome Outcome, searched bool, err error) {
	claimed, err := s.store.Claim(ctx, wanted, playing, claimLease)
	if err != nil || !claimed {
		return "", false, err
	}
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	outcome = s.search(fetchCtx, wanted)
	cancel()

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if ctx.Err() != nil && outcome != OutcomeDownloaded {
		// A stopped task learned nothing about this file.
		return "", false, errors.Join(ctx.Err(), s.store.Release(saveCtx, wanted))
	}
	return outcome, true, s.store.Finish(saveCtx, wanted, outcome)
}

func (s *Service) search(ctx context.Context, wanted Wanted) Outcome {
	found, err := s.finder.FindSubtitles(ctx, wanted.FileID, wanted.Language)
	if err != nil || found.AllFailed {
		return OutcomeFailed
	}
	candidates := choose(found, wanted.Language)
	for i, candidate := range candidates {
		if i >= maxDownloadTries || ctx.Err() != nil {
			break
		}
		err := s.finder.AddSubtitle(ctx, subtitles.DownloadRequest{
			ProviderName: candidate.Provider, SubtitleID: candidate.ID, MediaFileID: wanted.FileID,
			Language: candidate.Language, ReleaseName: candidate.ReleaseName,
			Score: candidate.Score, HearingImpaired: candidate.HearingImpaired,
		})
		if err == nil {
			return OutcomeDownloaded
		}
	}
	if len(candidates) > 0 || found.Incomplete {
		return OutcomeFailed
	}
	return OutcomeNotFound
}
