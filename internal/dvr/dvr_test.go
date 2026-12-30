package dvr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	errBoom = errors.New("boom")
	testNow = time.Date(2030, 1, 2, 20, 0, 0, 0, time.UTC)
)

func clock() time.Time { return testNow }

// fakeStore keeps rows in memory. A method named in fail returns errBoom.
type fakeStore struct {
	mu         sync.Mutex
	recordings map[string]Recording
	order      []string
	rules      []SeriesRule
	fail       map[string]bool
	dueMessage string
}

func newFakeStore(recs ...Recording) *fakeStore {
	f := &fakeStore{recordings: map[string]Recording{}, fail: map[string]bool{}}
	for _, rec := range recs {
		f.recordings[rec.ID] = rec
		f.order = append(f.order, rec.ID)
	}
	return f
}

func (f *fakeStore) begin(method string) error {
	f.mu.Lock()
	if f.fail[method] {
		return errBoom
	}
	return nil
}

func (f *fakeStore) setFail(method string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[method] = fail
}

func (f *fakeStore) get(id string) Recording {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.recordings[id]
}

func (f *fakeStore) ListRecordings(_ context.Context, status string) ([]Recording, error) {
	defer f.mu.Unlock()
	if err := f.begin("ListRecordings"); err != nil {
		return nil, err
	}
	var out []Recording
	for _, id := range f.order {
		if rec := f.recordings[id]; status == "" || rec.Status == status {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (f *fakeStore) GetRecording(_ context.Context, id string) (*Recording, error) {
	defer f.mu.Unlock()
	if err := f.begin("GetRecording"); err != nil {
		return nil, err
	}
	rec, ok := f.recordings[id]
	if !ok {
		return nil, nil
	}
	return &rec, nil
}

func (f *fakeStore) CreateRecording(_ context.Context, rec *Recording) (*Recording, error) {
	defer f.mu.Unlock()
	if err := f.begin("CreateRecording"); err != nil {
		return nil, err
	}
	out := *rec
	out.ID = "rec-" + rec.SeriesRuleID + "-" + rec.ProgramID + "-" + rec.ChannelID
	f.recordings[out.ID] = out
	f.order = append(f.order, out.ID)
	return &out, nil
}

func (f *fakeStore) UpdateRecording(_ context.Context, rec *Recording) (*Recording, error) {
	defer f.mu.Unlock()
	if err := f.begin("UpdateRecording"); err != nil {
		return nil, err
	}
	f.recordings[rec.ID] = *rec
	return rec, nil
}

func (f *fakeStore) CancelRecording(_ context.Context, id string) (*Recording, error) {
	defer f.mu.Unlock()
	if err := f.begin("CancelRecording"); err != nil {
		return nil, err
	}
	rec, ok := f.recordings[id]
	if !ok {
		return nil, nil
	}
	rec.Status = StatusCancelled
	f.recordings[id] = rec
	return &rec, nil
}

func (f *fakeStore) RecordingExists(context.Context, string, string) (bool, error) {
	return false, nil
}

func (f *fakeStore) ListActiveRecordingPairs(context.Context) (map[string]struct{}, error) {
	defer f.mu.Unlock()
	if err := f.begin("ListActiveRecordingPairs"); err != nil {
		return nil, err
	}
	out := map[string]struct{}{}
	for _, rec := range f.recordings {
		if rec.Status != StatusCancelled {
			out[PairKey(rec.ProgramID, rec.SeriesRuleID)] = struct{}{}
		}
	}
	return out, nil
}

func (f *fakeStore) FailDueRecordings(_ context.Context, _ time.Time, message string) (int, error) {
	defer f.mu.Unlock()
	if err := f.begin("FailDueRecordings"); err != nil {
		return 0, err
	}
	f.dueMessage = message
	return 3, nil
}

func (f *fakeStore) ListSeriesRules(context.Context) ([]SeriesRule, error) {
	defer f.mu.Unlock()
	if err := f.begin("ListSeriesRules"); err != nil {
		return nil, err
	}
	return append([]SeriesRule(nil), f.rules...), nil
}

func (f *fakeStore) GetSeriesRule(_ context.Context, id string) (*SeriesRule, error) {
	defer f.mu.Unlock()
	if err := f.begin("GetSeriesRule"); err != nil {
		return nil, err
	}
	for _, rule := range f.rules {
		if rule.ID == id {
			return &rule, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) CreateSeriesRule(_ context.Context, rule *SeriesRule) (*SeriesRule, error) {
	defer f.mu.Unlock()
	if err := f.begin("CreateSeriesRule"); err != nil {
		return nil, err
	}
	out := *rule
	out.ID = "rule-new"
	f.rules = append(f.rules, out)
	return &out, nil
}

func (f *fakeStore) DeleteSeriesRule(_ context.Context, id string) error {
	defer f.mu.Unlock()
	if err := f.begin("DeleteSeriesRule"); err != nil {
		return err
	}
	for i, rule := range f.rules {
		if rule.ID == id {
			f.rules = append(f.rules[:i], f.rules[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

type fakeGuide struct {
	programs []Program
	channels []Channel
	fail     map[string]bool
	until    time.Time
}

func (g *fakeGuide) Program(_ context.Context, id string) (*Program, error) {
	if g.fail["Program"] {
		return nil, errBoom
	}
	for _, p := range g.programs {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, nil
}

func (g *fakeGuide) UpcomingPrograms(_ context.Context, until time.Time) ([]Program, error) {
	g.until = until
	if g.fail["UpcomingPrograms"] {
		return nil, errBoom
	}
	return g.programs, nil
}

func (g *fakeGuide) Channel(_ context.Context, id string) (*Channel, error) {
	if g.fail["Channel"] {
		return nil, errBoom
	}
	for _, ch := range g.channels {
		if ch.ID == id {
			return &ch, nil
		}
	}
	return nil, nil
}

func (g *fakeGuide) Channels(context.Context) ([]Channel, error) {
	if g.fail["Channels"] {
		return nil, errBoom
	}
	return g.channels, nil
}

// fakeCapture writes nothing itself; tests end it early with exit.
type fakeCapture struct {
	path   string
	once   sync.Once
	done   chan struct{}
	err    error
	closed bool
}

func (c *fakeCapture) Done() <-chan struct{} { return c.done }
func (c *fakeCapture) Err() error            { return c.err }
func (c *fakeCapture) Path() string          { return c.path }

func (c *fakeCapture) Close() error {
	c.once.Do(func() {
		c.closed = true
		close(c.done)
	})
	return nil
}

func (c *fakeCapture) exit(err error) {
	c.once.Do(func() {
		c.err = err
		close(c.done)
	})
}

type fakeCapturer struct {
	err      error
	content  string
	requests []CaptureRequest
	captures []*fakeCapture
	released int
	// onRelease runs as the recorder lets go of the source.
	onRelease func()
}

func (c *fakeCapturer) Start(_ context.Context, req CaptureRequest) (Capture, func(), error) {
	c.requests = append(c.requests, req)
	if c.err != nil {
		return nil, nil, c.err
	}
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o750); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(req.OutputPath, []byte(c.content), 0o600); err != nil {
		return nil, nil, err
	}
	capture := &fakeCapture{path: req.OutputPath, done: make(chan struct{})}
	c.captures = append(c.captures, capture)
	return capture, func() {
		c.released++
		if c.onRelease != nil {
			c.onRelease()
		}
	}, nil
}

func dueRecording(id string) Recording {
	return Recording{
		ID: id, ChannelID: "ch", Title: "Evening News", Status: StatusScheduled,
		Start: testNow.Add(-time.Minute), Stop: testNow.Add(time.Hour),
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond) //nolint:forbidigo // Polls observable state against a deadline.
	}
}

func wantCounts(t *testing.T, r *Recorder, started, completed, failed int) {
	t.Helper()
	s, c, f, err := r.Process(t.Context())
	if err != nil || s != started || c != completed || f != failed {
		t.Fatalf("Process = %d started, %d completed, %d failed, %v; want %d, %d, %d",
			s, c, f, err, started, completed, failed)
	}
}

func TestOwnerMatches(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ownerUser    int
		ownerProfile string
		userID       int
		profileID    string
		want         bool
	}{
		{"unowned row", 0, "", 1, "p", false},
		{"same user and profile", 1, "p", 1, "p", true},
		{"other user", 2, "p", 1, "p", false},
		{"other profile", 1, "q", 1, "p", false},
	} {
		if got := OwnerMatches(tc.ownerUser, tc.ownerProfile, tc.userID, tc.profileID); got != tc.want {
			t.Errorf("%s: OwnerMatches = %v", tc.name, got)
		}
	}
}

func TestFilenames(t *testing.T) {
	for in, want := range map[string]string{
		"  Hello/World\x00  ":    "Hello_World",
		"":                       "",
		"../..":                  "",
		strings.Repeat("a", 100): strings.Repeat("a", 80),
	} {
		if got := sanitizeFilename(in); got != want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
	if got := shortID("abcdefghijklmnop"); got != "ijklmnop" {
		t.Errorf("shortID long = %q", got)
	}
	if got := shortID(" short "); got != "short" {
		t.Errorf("shortID short = %q", got)
	}
}
