package autofetch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prairie-server/prairie-server/internal/subtitles"
)

type fakeStore struct {
	mu       sync.Mutex
	due      []Wanted
	missing  []Wanted
	refuse   bool
	finished map[Wanted]Outcome
	released []Wanted
	playing  []bool

	untranscribed []Wanted
}

func (s *fakeStore) Untranscribed(_ context.Context, _ []string, fileID, _ int) ([]Wanted, error) {
	return slices.DeleteFunc(slices.Clone(s.untranscribed), func(w Wanted) bool { return fileID != 0 && w.FileID != fileID }), nil
}

type transcription struct {
	wanted  Wanted
	playing bool
}

type fakeTranscriber struct {
	off  bool
	made []transcription
}

func (f *fakeTranscriber) TranscribeEnabled() bool { return !f.off }
func (f *fakeTranscriber) TranscribeMissing(_ context.Context, fileID int, language string, playing bool) (bool, error) {
	f.made = append(f.made, transcription{Wanted{fileID, language}, playing})
	return fileID != 9, nil // file 9 has no usable audio
}

func (s *fakeStore) Due(context.Context, []string, int) ([]Wanted, error) { return s.due, nil }
func (s *fakeStore) MissingFrom(_ context.Context, fileID int, _ []string) ([]Wanted, error) {
	return slices.DeleteFunc(slices.Clone(s.missing), func(w Wanted) bool { return w.FileID != fileID }), nil
}
func (s *fakeStore) Claim(_ context.Context, _ Wanted, playing bool, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.playing = append(s.playing, playing)
	return !s.refuse, nil
}
func (s *fakeStore) Finish(ctx context.Context, wanted Wanted, outcome Outcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished == nil {
		s.finished = map[Wanted]Outcome{}
	}
	s.finished[wanted] = outcome
	return ctx.Err()
}
func (s *fakeStore) Release(ctx context.Context, wanted Wanted) error {
	s.released = append(s.released, wanted)
	return ctx.Err()
}

type fakeFinder struct {
	unconfigured bool
	find         func(ctx context.Context, fileID int) (Found, error)
	addErrs      map[string]error
	mu           sync.Mutex
	tried        []string
}

func (f *fakeFinder) SubtitleProvidersConfigured() bool { return !f.unconfigured }
func (f *fakeFinder) FindSubtitles(ctx context.Context, fileID int, _ string) (Found, error) {
	return f.find(ctx, fileID)
}
func (f *fakeFinder) AddSubtitle(_ context.Context, req subtitles.DownloadRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tried = append(f.tried, req.SubtitleID)
	return f.addErrs[req.SubtitleID]
}

type fakeSettings map[string]string

func (s fakeSettings) Get(_ context.Context, key string) (string, error) { return s[key], nil }

var enabled = fakeSettings{SettingEnabled: "true"}

func newTestService(store Store, finder Finder, settings Settings) *Service {
	service := NewService(store, finder, settings)
	service.pause = 0
	return service
}

func movieResults(ids ...string) Found {
	var found Found
	for _, id := range ids {
		found.Results = append(found.Results, subtitles.SubtitleResult{ID: id, Language: "en", ReleaseName: "Movie.1999", Score: 80})
	}
	return found
}

func TestTranscribesWhatNoProviderHas(t *testing.T) {
	on := fakeSettings{SettingEnabled: "true", SettingTranscribe: "true"}
	for _, tc := range []struct {
		name     string
		settings fakeSettings
		off      bool
		want     int
	}{
		{"on", on, false, 1},
		{"setting off", enabled, false, 0},
		{"no speech model", on, true, 0},
		{"downloads off", fakeSettings{SettingTranscribe: "true"}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{untranscribed: []Wanted{{1, "en"}, {9, "en"}}}
			transcriber := &fakeTranscriber{off: tc.off}
			service := newTestService(store, &fakeFinder{}, tc.settings)
			service.SetTranscriber(transcriber)
			result, err := service.Run(t.Context(), nil)
			if err != nil || result.Transcribing != tc.want {
				t.Fatalf("Run = %+v, %v; want %d transcribing", result, err, tc.want)
			}
			if err := service.fetchPlaying(t.Context(), 1); err != nil {
				t.Fatal(err)
			}
			var want []transcription
			if tc.want > 0 {
				want = []transcription{{Wanted{1, "en"}, false}, {Wanted{9, "en"}, false}, {Wanted{1, "en"}, true}}
			}
			if !slices.Equal(transcriber.made, want) {
				t.Errorf("transcribed %v, want %v", transcriber.made, want)
			}
		})
	}
}

func TestRunRecordsEachOutcome(t *testing.T) {
	broken := errors.New("broken")
	store := &fakeStore{due: []Wanted{{1, "en"}, {2, "en"}, {3, "en"}, {4, "en"}, {5, "en"}}}
	finder := &fakeFinder{
		addErrs: map[string]error{"bad": broken},
		find: func(_ context.Context, fileID int) (Found, error) {
			switch fileID {
			case 1:
				return movieResults("bad", "good"), nil
			case 2:
				return Found{}, nil
			case 3:
				return Found{Incomplete: true}, nil
			case 4:
				return movieResults("bad"), nil
			default:
				return Found{}, broken
			}
		},
	}
	result, err := newTestService(store, finder, enabled).Run(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Result{Searched: 5, Downloaded: 1, NotFound: 1, Failed: 3}); result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
	want := []Outcome{OutcomeDownloaded, OutcomeNotFound, OutcomeFailed, OutcomeFailed, OutcomeFailed}
	for i, outcome := range want {
		if got := store.finished[store.due[i]]; got != outcome {
			t.Errorf("file %d outcome = %q, want %q", i+1, got, outcome)
		}
	}
	if !slices.Equal(finder.tried, []string{"bad", "good", "bad"}) {
		t.Errorf("tried = %v", finder.tried)
	}
}

func TestRunStopsWhenProvidersStopAnswering(t *testing.T) {
	store := &fakeStore{}
	for id := range 20 {
		store.due = append(store.due, Wanted{id + 1, "en"})
	}
	finder := &fakeFinder{find: func(context.Context, int) (Found, error) { return Found{AllFailed: true}, nil }}
	result, err := newTestService(store, finder, enabled).Run(t.Context(), nil)
	if err != nil || !result.Stopped || result.Searched != maxConsecutiveFailures {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestRunWithoutTheFeatureOrProviders(t *testing.T) {
	finder := &fakeFinder{unconfigured: true}
	if result, err := newTestService(&fakeStore{}, finder, fakeSettings{}).Run(t.Context(), nil); err != nil || !result.Disabled {
		t.Fatalf("off: result = %+v, err = %v", result, err)
	}
	if _, err := newTestService(&fakeStore{}, finder, enabled).Run(t.Context(), nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("no provider: err = %v", err)
	}
	var hook *Hook
	hook.PlaybackStarted(t.Context(), 1)
	if _, err := hook.Run(t.Context(), nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil hook: err = %v", err)
	}
}

func TestRunSkipsAnotherServersSearch(t *testing.T) {
	store := &fakeStore{due: []Wanted{{1, "en"}}, refuse: true}
	result, err := newTestService(store, &fakeFinder{}, enabled).Run(t.Context(), nil)
	if err != nil || result != (Result{}) {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestRunCancelledReleasesTheClaim(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	store := &fakeStore{due: []Wanted{{1, "en"}, {2, "en"}}}
	finder := &fakeFinder{find: func(ctx context.Context, _ int) (Found, error) {
		cancel()
		return Found{}, ctx.Err()
	}}
	if _, err := newTestService(store, finder, enabled).Run(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(store.finished) != 0 || !slices.Equal(store.released, []Wanted{{1, "en"}}) {
		t.Fatalf("finished = %v, released = %v", store.finished, store.released)
	}
}

func TestPlaybackDownloadsEvenAfterTheViewerStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{missing: []Wanted{{7, "en"}, {7, "fr"}, {8, "en"}}}
		finder := &fakeFinder{find: func(ctx context.Context, _ int) (Found, error) { return movieResults("good"), ctx.Err() }}
		hook := &Hook{}
		hook.Set(newTestService(store, finder, fakeSettings{SettingEnabled: "true", SettingLanguages: "en,fr"}))
		ctx, cancel := context.WithCancel(t.Context())
		hook.PlaybackStarted(ctx, 7)
		cancel()
		synctest.Wait()
		// The one result is English, so the French search finds nothing.
		if store.finished[Wanted{7, "en"}] != OutcomeDownloaded || store.finished[Wanted{7, "fr"}] != OutcomeNotFound || len(store.finished) != 2 {
			t.Fatalf("finished = %v", store.finished)
		}
		if !slices.Equal(store.playing, []bool{true, true}) {
			t.Fatalf("playing = %v", store.playing)
		}
	})
}

func TestPlaybackQueueIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		store := &fakeStore{}
		for id := range playbackQueue + 10 {
			store.missing = append(store.missing, Wanted{id + 1, "en"})
		}
		var mu sync.Mutex
		running, most := 0, 0
		finder := &fakeFinder{find: func(context.Context, int) (Found, error) {
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			<-release
			mu.Lock()
			running--
			mu.Unlock()
			return Found{}, nil
		}}
		service := newTestService(store, finder, enabled)
		for _, wanted := range store.missing {
			service.PlaybackStarted(t.Context(), wanted.FileID)
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		if most != playbackSlots || len(store.finished) != playbackQueue {
			t.Fatalf("most at once = %d, searched = %d", most, len(store.finished))
		}
	})
}

// providerResults gives each provider one subtitle, named after it.
func providerResults(providers ...string) Found {
	found := movieResults(providers...)
	for i, provider := range providers {
		found.Results[i].Provider = provider
		found.Results[i].Score = float64(90 - i)
	}
	return found
}

func TestRunWorksAroundAProvidersLimit(t *testing.T) {
	const files = maxConsecutiveFailures + 2
	limit := &subtitles.LimitError{RetryAfter: 5 * time.Hour}
	for _, tc := range []struct {
		name      string
		settings  fakeSettings
		providers []string
		want      Result
		tried     int
	}{
		{"another provider has it", enabled, []string{"limited", "open"}, Result{Searched: files, Downloaded: files}, files + 1},
		{"made from the audio", fakeSettings{SettingEnabled: "true", SettingTranscribe: "true"}, []string{"limited"}, Result{Searched: files, NotFound: files}, 1},
		{"no other way", enabled, []string{"limited"}, Result{Searched: files, Failed: files}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{}
			for id := range files {
				store.due = append(store.due, Wanted{id + 1, "en"})
			}
			finder := &fakeFinder{
				addErrs: map[string]error{"limited": fmt.Errorf("download: %w", limit)},
				find:    func(context.Context, int) (Found, error) { return providerResults(tc.providers...), nil },
			}
			service := newTestService(store, finder, tc.settings)
			service.SetTranscriber(&fakeTranscriber{})
			result, err := service.Run(t.Context(), nil)
			if err != nil || result != tc.want {
				t.Fatalf("Run = %+v, %v; want %+v", result, err, tc.want)
			}
			if len(finder.tried) != tc.tried {
				t.Errorf("downloads tried = %v, want %d", finder.tried, tc.tried)
			}
		})
	}
}

func TestProviderIsUsedAgainAfterItsLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{due: []Wanted{{1, "en"}}}
		finder := &fakeFinder{
			addErrs: map[string]error{"limited": &subtitles.LimitError{RetryAfter: time.Hour}},
			find:    func(context.Context, int) (Found, error) { return providerResults("limited"), nil },
		}
		service := newTestService(store, finder, enabled)
		for _, want := range []int{1, 1, 2} {
			if _, err := service.Run(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			if len(finder.tried) != want {
				t.Fatalf("downloads tried = %d, want %d", len(finder.tried), want)
			}
			time.Sleep(40 * time.Minute) //nolint:forbidigo // synctest fake clock; this moves it past the limit.
		}
	})
}
