package trailers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

type fakeSettings map[string]string

func (f fakeSettings) Get(_ context.Context, key string) (string, error) { return f[key], nil }

const testFolder = "folder"

type fakeStore struct {
	candidates []Candidate
	ready      []Download
	unused     []Download
	failed     map[string]time.Time
	attempts   map[string]int
	deleted    []string
	readyErr   error
}

func (f *fakeStore) Candidates(context.Context, time.Time, int) ([]Candidate, error) {
	return f.candidates, nil
}

func (f *fakeStore) Ready(context.Context) ([]Download, error) {
	return slices.DeleteFunc(slices.Clone(f.ready), func(d Download) bool { return slices.Contains(f.deleted, d.SiteKey) }), nil
}
func (f *fakeStore) Unused(context.Context) ([]Download, error) { return f.unused, nil }
func (f *fakeStore) MarkReady(_ context.Context, d Download) error {
	if f.readyErr != nil {
		return f.readyErr
	}
	f.ready = append(f.ready, d)
	return nil
}

func (f *fakeStore) MarkFailed(_ context.Context, key, _ string, attempts int, next time.Time) error {
	if f.failed == nil {
		f.failed, f.attempts = map[string]time.Time{}, map[string]int{}
	}
	f.failed[key], f.attempts[key] = next, attempts
	return nil
}

func (f *fakeStore) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

type fakeFetcher struct {
	missing bool
	fail    map[string]error
	calls   []string
	onFetch func()
}

func (f *fakeFetcher) Available() bool { return !f.missing }
func (f *fakeFetcher) Fetch(ctx context.Context, key, dir string) (string, error) {
	f.calls = append(f.calls, key)
	if f.onFetch != nil {
		f.onFetch()
	}
	if err := errors.Join(ctx.Err(), f.fail[key]); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "trailer.mp4")
	return path, os.WriteFile(path, []byte("video"), 0o600)
}

func key(n int) string { return fmt.Sprintf("video%06d", n) }

func newTestService(t *testing.T, store *fakeStore, fetcher *fakeFetcher) *Service {
	t.Helper()
	return &Service{
		Store: store, Fetcher: fetcher, Dir: filepath.Join(t.TempDir(), "trailers"),
		Settings: fakeSettings{SettingEnabled: "true", SettingLimitGB: "1"},
		Now:      func() time.Time { return testNow },
	}
}

func run(t *testing.T, s *Service) Result {
	t.Helper()
	result, err := s.Run(t.Context(), func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// stored writes the file of a download the store already knows.
func stored(t *testing.T, s *Service, n int, size int64) Download {
	t.Helper()
	d := Download{SiteKey: key(n), FileName: fileName(key(n)), FolderID: testFolder, Size: size, DownloadedAt: testNow}
	writeFile(t, s, folderIDFile, testFolder)
	writeFile(t, s, d.FileName, "video")
	return d
}

func writeFile(t *testing.T, s *Service, name, content string) {
	t.Helper()
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, s *Service) []string {
	t.Helper()
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Name() != folderIDFile {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestRunDownloadsAndRecordsFailures(t *testing.T) {
	store := &fakeStore{candidates: []Candidate{{SiteKey: key(1)}, {SiteKey: key(2), Attempts: 1}, {SiteKey: "../escape"}}}
	fetcher := &fakeFetcher{fail: map[string]error{key(2): errors.New("private video")}}
	s := newTestService(t, store, fetcher)
	if got, want := run(t, s), (Result{Downloaded: 1, Failed: 2}); got != want {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
	if got := files(t, s); !slices.Equal(got, []string{fileName(key(1))}) {
		t.Fatalf("files = %v", got)
	}
	if len(store.ready) != 1 || store.ready[0].Size != 5 || !store.failed[key(2)].Equal(testNow.Add(7*day)) {
		t.Fatalf("ready = %+v, failed = %v", store.ready, store.failed)
	}
	if slices.Contains(fetcher.calls, "../escape") {
		t.Fatal("an unsafe key reached the downloader")
	}
}

func TestRunWhenOffOnlyTidies(t *testing.T) {
	store := &fakeStore{candidates: []Candidate{{SiteKey: key(9)}}}
	fetcher := &fakeFetcher{}
	s := newTestService(t, store, fetcher)
	s.Settings = fakeSettings{SettingEnabled: "false"}
	store.ready = []Download{stored(t, s, 1, 5), stored(t, s, 2, 5)}
	store.unused = store.ready[:1]
	if got, want := run(t, s), (Result{Disabled: true, Removed: 1}); got != want || len(fetcher.calls) != 0 {
		t.Fatalf("result = %+v, calls = %v", got, fetcher.calls)
	}
	if got := files(t, s); !slices.Equal(got, []string{fileName(key(2))}) {
		t.Fatalf("files = %v", got)
	}
}

func TestRunWithoutTheProgram(t *testing.T) {
	s := newTestService(t, &fakeStore{}, &fakeFetcher{missing: true})
	if _, err := s.Run(t.Context(), func(int, int) {}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunStopsAtTheLimit(t *testing.T) {
	store := &fakeStore{candidates: []Candidate{{SiteKey: key(9)}}}
	fetcher := &fakeFetcher{}
	s := newTestService(t, store, fetcher)
	store.ready = []Download{stored(t, s, 1, bytesPerGB-maxFileBytes+1)}
	if got := run(t, s); !got.Full || got.Removed != 0 || len(fetcher.calls) != 0 {
		t.Fatalf("result = %+v, calls = %v", got, fetcher.calls)
	}
}

func TestRunRemovesOldestAfterTheLimitWasLowered(t *testing.T) {
	store := &fakeStore{}
	s := newTestService(t, store, &fakeFetcher{})
	store.ready = []Download{stored(t, s, 1, bytesPerGB/2), stored(t, s, 2, bytesPerGB/2), stored(t, s, 3, bytesPerGB/2)}
	if got := run(t, s); got.Removed != 1 || !slices.Equal(store.deleted, []string{key(1)}) {
		t.Fatalf("result = %+v, deleted = %v", got, store.deleted)
	}
}

func TestRunForgetsMissingFilesAndClearsLeftovers(t *testing.T) {
	store := &fakeStore{}
	s := newTestService(t, store, &fakeFetcher{})
	kept := stored(t, s, 1, 5)
	store.ready = []Download{kept, {SiteKey: key(2), FileName: fileName(key(2)), FolderID: testFolder, Size: 5}}
	for _, dir := range []string{partialPrefix + "123", "not-ours"} {
		if err := os.Mkdir(filepath.Join(s.Dir, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if got := run(t, s); got.Removed != 0 || !slices.Equal(store.deleted, []string{key(2)}) {
		t.Fatalf("result = %+v, deleted = %v", got, store.deleted)
	}
	if got := files(t, s); !slices.Equal(got, []string{"not-ours", kept.FileName}) {
		t.Fatalf("files = %v", got)
	}
}

func TestRunLeavesAnotherFoldersTrailersAlone(t *testing.T) {
	for name, id := range map[string]string{"not mounted": "", "another server's": "other"} {
		t.Run(name, func(t *testing.T) {
			d := Download{SiteKey: key(1), FileName: fileName(key(1)), FolderID: testFolder, Size: 5}
			store := &fakeStore{ready: []Download{d}, unused: []Download{d}, candidates: []Candidate{{SiteKey: key(2)}}}
			fetcher := &fakeFetcher{}
			s := newTestService(t, store, fetcher)
			if id != "" {
				writeFile(t, s, folderIDFile, id)
				writeFile(t, s, fileName(key(3)), "video")
			}
			for _, enabled := range []string{"true", "false"} {
				s.Settings = fakeSettings{SettingEnabled: enabled}
				if _, err := s.Run(t.Context(), func(int, int) {}); !errors.Is(err, ErrWrongFolder) {
					t.Fatalf("enabled = %s: err = %v", enabled, err)
				}
			}
			if len(store.deleted) != 0 || len(fetcher.calls) != 0 {
				t.Fatalf("deleted = %v, calls = %v", store.deleted, fetcher.calls)
			}
			if id != "" && len(files(t, s)) != 1 {
				t.Fatal("a file in another folder was deleted")
			}
		})
	}
}

func TestRunStartsOverInAFolderWithAnEmptyID(t *testing.T) {
	store := &fakeStore{
		ready:      []Download{{SiteKey: key(1), FileName: fileName(key(1)), FolderID: "lost", Size: 5}},
		candidates: []Candidate{{SiteKey: key(2)}},
	}
	s := newTestService(t, store, &fakeFetcher{})
	writeFile(t, s, folderIDFile, "")
	if got := run(t, s); got.Downloaded != 1 || !slices.Equal(store.deleted, []string{key(1)}) {
		t.Fatalf("result = %+v, deleted = %v", got, store.deleted)
	}
	// The next pass knows the folder again.
	store.candidates = nil
	if got := run(t, s); got != (Result{}) || !slices.Equal(files(t, s), []string{fileName(key(2))}) {
		t.Fatalf("result = %+v, files = %v", got, files(t, s))
	}
}

func TestRunDeletesOnlyItsOwnUnrecordedFiles(t *testing.T) {
	store := &fakeStore{}
	s := newTestService(t, store, &fakeFetcher{})
	kept := stored(t, s, 1, 5)
	store.ready = []Download{kept}
	for _, name := range []string{fileName(key(2)), "holiday2024.mp4", filePrefix + "notes.mp4"} {
		writeFile(t, s, name, "video")
	}
	run(t, s)
	want := []string{"holiday2024.mp4", filePrefix + "notes.mp4", kept.FileName}
	if got := files(t, s); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestRunWhenOffMakesNoFolder(t *testing.T) {
	s := newTestService(t, &fakeStore{}, &fakeFetcher{})
	s.Settings = fakeSettings{SettingEnabled: "false"}
	run(t, s)
	if _, err := os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunStopsWhenYouTubeKeepsRefusing(t *testing.T) {
	store := &fakeStore{}
	fetcher := &fakeFetcher{fail: map[string]error{}}
	for n := range stopAfter + 3 {
		store.candidates = append(store.candidates, Candidate{SiteKey: key(n)})
		fetcher.fail[key(n)] = errors.New("HTTP 429")
	}
	store.candidates[0].Attempts = 1
	if got := run(t, newTestService(t, store, fetcher)); !got.Stopped || got.Failed != stopAfter || len(fetcher.calls) != stopAfter {
		t.Fatalf("result = %+v, calls = %d", got, len(fetcher.calls))
	}
	// The trailers are not to blame: they wait a day and nothing is counted.
	if store.attempts[key(0)] != 1 || store.attempts[key(1)] != 0 || len(store.failed) != stopAfter {
		t.Fatalf("attempts = %v, failed = %v", store.attempts, store.failed)
	}
	for siteKey, next := range store.failed {
		if !next.Equal(testNow.Add(day)) {
			t.Fatalf("%s waits until %v", siteKey, next)
		}
	}
}

func TestRunCancelledDoesNotBlameTheTrailer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &fakeStore{candidates: []Candidate{{SiteKey: key(1)}}}
	s := newTestService(t, store, &fakeFetcher{onFetch: cancel})
	if _, err := s.Run(ctx, func(int, int) {}); !errors.Is(err, context.Canceled) || len(store.failed) != 0 {
		t.Fatalf("err = %v, failed = %v", err, store.failed)
	}
	if got := files(t, s); len(got) != 0 {
		t.Fatalf("files = %v", got)
	}
}

func TestRunDropsAFileItCannotRecord(t *testing.T) {
	store := &fakeStore{candidates: []Candidate{{SiteKey: key(1)}}, readyErr: errors.New("database is down")}
	s := newTestService(t, store, &fakeFetcher{})
	if got := run(t, s); got.Failed != 1 || len(files(t, s)) != 0 {
		t.Fatalf("result = %+v", got)
	}
}

func TestChildEnvHidesServerSecrets(t *testing.T) {
	env := childEnv(func(name string) (string, bool) { return "x", name == "PATH" || strings.Contains(name, "SECRET") })
	if !slices.Equal(env, []string{"PATH=x"}) {
		t.Fatalf("env = %v", env)
	}
	for _, name := range passedEnv {
		if strings.Contains(name, "SECRET") || strings.Contains(name, "DATABASE") {
			t.Fatalf("%s is passed on", name)
		}
	}
}

func TestYTDLPArgsEndWithTheVideo(t *testing.T) {
	args := ytDLPArgs("-abcdefghij", "/dir", "ffmpeg")
	if got := args[len(args)-2:]; !slices.Equal(got, []string{"--", "https://www.youtube.com/watch?v=-abcdefghij"}) {
		t.Fatalf("args end with %v", got)
	}
	if slices.Contains(args, "--ffmpeg-location") {
		t.Fatal("a bare ffmpeg name must be left to PATH")
	}
}

func TestRunGoesPastVideosThatAreGone(t *testing.T) {
	store, fetcher := &fakeStore{}, &fakeFetcher{fail: map[string]error{}}
	for n := range stopAfter + 1 {
		store.candidates = append(store.candidates, Candidate{SiteKey: key(n), Attempts: 1})
		fetcher.fail[key(n)] = fmt.Errorf("%w: private", ErrVideo)
	}
	store.candidates = append(store.candidates, Candidate{SiteKey: key(99)})
	result := run(t, newTestService(t, store, fetcher))
	if result != (Result{Downloaded: 1, Failed: stopAfter + 1}) {
		t.Fatalf("result = %+v", result)
	}
	for n := range stopAfter + 1 {
		if store.attempts[key(n)] != 2 || !store.failed[key(n)].Equal(testNow.Add(7*day)) {
			t.Fatalf("video %d: attempts = %d, next = %v", n, store.attempts[key(n)], store.failed[key(n)])
		}
	}
}

func TestVideoRefused(t *testing.T) {
	for message, want := range map[string]bool{
		"ERROR: [youtube] x: Private video. Sign in if you've been granted access to this video":           true,
		"ERROR: [youtube] x: Video unavailable. This video has been removed by the uploader":               true,
		"ERROR: [youtube] x: The uploader has not made this video available in your country":               true,
		"ERROR: [youtube] x: Sign in to confirm your age. This video may be inappropriate for some users.": true,
		"ERROR: [youtube] x: Sign in to confirm you\u2019re not a bot":                                     false,
		"ERROR: [youtube] x: Video unavailable. This content isn't available, try again later.":            false,
		"ERROR: unable to download video data: HTTP Error 403: Forbidden":                                  false,
		"": false,
	} {
		if got := videoRefused(message); got != want {
			t.Errorf("videoRefused(%q) = %v", message, got)
		}
	}
}
