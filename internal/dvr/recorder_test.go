package dvr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNewRecorderDefaults(t *testing.T) {
	r := NewRecorder(newFakeStore(), &fakeCapturer{}, "", nil)
	if want := filepath.Join(os.TempDir(), "prairie-dvr"); r.Root() != want {
		t.Fatalf("Root = %q, want %q", r.Root(), want)
	}
	if r.now == nil {
		t.Fatal("no clock")
	}
}

func TestProcessNeedsAStore(t *testing.T) {
	var none *Recorder
	for _, r := range []*Recorder{none, NewRecorder(nil, nil, "", nil)} {
		if _, _, _, err := r.Process(t.Context()); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestRecordsFromStartToStop(t *testing.T) {
	store := newFakeStore(dueRecording("recording-12345678"))
	capturer := &fakeCapturer{content: "ts"}
	capturer.onRelease = func() {
		// A backend looks for the stored recording once it has let go.
		if got := store.get("recording-12345678").Status; got != StatusRecording {
			t.Errorf("status when the source was released = %q", got)
		}
	}
	now := testNow
	r := NewRecorder(store, capturer, t.TempDir(), func() time.Time { return now })

	wantCounts(t, r, 1, 0, 0)
	rec := store.get("recording-12345678")
	want := filepath.Join(r.Root(), "2030-01-02", "Evening_News_195900_12345678.ts")
	if rec.Status != StatusRecording || rec.Path != want {
		t.Fatalf("started recording = %+v, want path %q", rec, want)
	}
	req := capturer.requests[0]
	if req.ChannelID != "ch" || req.OutputPath != want || !req.StopAt.Equal(rec.Stop.Add(stopGrace)) {
		t.Fatalf("request = %+v", req)
	}
	if capturer.released != 1 {
		t.Fatalf("released %d times", capturer.released)
	}

	wantCounts(t, r, 0, 0, 0) // still running
	if capturer.captures[0].closed {
		t.Fatal("capture closed before its stop time")
	}

	now = rec.Stop
	wantCounts(t, r, 0, 1, 0)
	if got := store.get(rec.ID); got.Status != StatusCompleted || got.LastError != "" {
		t.Fatalf("finished recording = %+v", got)
	}
	if !capturer.captures[0].closed {
		t.Fatal("capture left running")
	}
}

func TestStartIsNotRepeatedWhileCapturing(t *testing.T) {
	rec := dueRecording("rec")
	capturer := &fakeCapturer{}
	r := NewRecorder(newFakeStore(rec), capturer, t.TempDir(), clock)
	for range 2 {
		if err := r.startRecording(t.Context(), &rec); err != nil {
			t.Fatal(err)
		}
	}
	if len(capturer.requests) != 1 {
		t.Fatalf("captures started = %d", len(capturer.requests))
	}
}

func TestStartFailures(t *testing.T) {
	store := newFakeStore(dueRecording("rec"))
	capturer := &fakeCapturer{err: fmt.Errorf("%w: updating", ErrNotReady)}
	r := NewRecorder(store, capturer, t.TempDir(), clock)

	wantCounts(t, r, 0, 0, 0)
	if got := store.get("rec").Status; got != StatusScheduled {
		t.Fatalf("a source that is not ready yet left status %q", got)
	}

	capturer.err = errBoom
	wantCounts(t, r, 0, 0, 1)
	if got := store.get("rec"); got.Status != StatusFailed || got.LastError != "boom" {
		t.Fatalf("failed start = %+v", got)
	}
}

func TestMissedRecordingFails(t *testing.T) {
	missed := dueRecording("missed")
	missed.Stop = testNow
	early := dueRecording("early")
	early.Start = testNow.Add(time.Minute)
	store := newFakeStore(missed, early)
	wantCounts(t, NewRecorder(store, &fakeCapturer{}, t.TempDir(), clock), 0, 0, 1)
	if got := store.get("missed"); got.Status != StatusFailed || got.LastError == "" {
		t.Fatalf("missed = %+v", got)
	}
	if got := store.get("early").Status; got != StatusScheduled {
		t.Fatalf("early = %q", got)
	}
}

func TestProcessReportsStoreErrors(t *testing.T) {
	store := newFakeStore(dueRecording("rec"))
	store.setFail("ListRecordings", true)
	r := NewRecorder(store, &fakeCapturer{}, t.TempDir(), clock)
	if _, _, _, err := r.Process(t.Context()); !errors.Is(err, errBoom) {
		t.Fatalf("list error = %v", err)
	}

	store.setFail("ListRecordings", false)
	store.setFail("UpdateRecording", true)
	capturer := &fakeCapturer{}
	r = NewRecorder(store, capturer, t.TempDir(), clock)
	if _, _, _, err := r.Process(t.Context()); !errors.Is(err, errBoom) {
		t.Fatalf("start update error = %v", err)
	}
	if !capturer.captures[0].closed || len(r.active) != 0 || capturer.released != 1 {
		t.Fatal("a recording that could not be stored kept its capture")
	}

	missed := dueRecording("missed")
	missed.Stop = testNow
	store = newFakeStore(missed)
	store.setFail("UpdateRecording", true)
	r = NewRecorder(store, &fakeCapturer{}, t.TempDir(), clock)
	if _, _, _, err := r.Process(t.Context()); !errors.Is(err, errBoom) {
		t.Fatalf("missed update error = %v", err)
	}
}

func TestFinishWithoutAUsableFile(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "empty.ts")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(root, "full.ts")
	if err := os.WriteFile(full, []byte("ts"), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := func(id, path string) Recording {
		rec := dueRecording(id)
		rec.Status, rec.Stop, rec.Path = StatusRecording, testNow, path
		return rec
	}

	store := newFakeStore(ended("empty", empty), ended("gone", filepath.Join(root, "gone.ts")))
	wantCounts(t, NewRecorder(store, &fakeCapturer{}, root, clock), 0, 0, 2)
	if got := store.get("empty"); got.Status != StatusFailed || got.LastError != "recording file empty" {
		t.Fatalf("empty = %+v", got)
	}
	if got := store.get("gone"); got.Status != StatusFailed || got.LastError == "" {
		t.Fatalf("gone = %+v", got)
	}

	store = newFakeStore(ended("empty", empty), ended("full", full))
	store.setFail("UpdateRecording", true)
	wantCounts(t, NewRecorder(store, &fakeCapturer{}, root, clock), 0, 0, 2)
}

func TestFinishFallsBackToTheCapturePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.ts")
	if err := os.WriteFile(path, []byte("ts"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := dueRecording("rec")
	store := newFakeStore(rec)
	r := NewRecorder(store, &fakeCapturer{}, t.TempDir(), clock)
	r.active["rec"] = &fakeCapture{path: path, done: make(chan struct{})}
	if err := r.finishRecording(t.Context(), &rec, false); err != nil {
		t.Fatal(err)
	}
	if got := store.get("rec"); got.Path != path || got.Status != StatusCompleted {
		t.Fatalf("finished = %+v", got)
	}
}

func TestCancelledRecordingLetsGoOfItsCapture(t *testing.T) {
	store := newFakeStore(dueRecording("rec"))
	capturer := &fakeCapturer{content: "ts"}
	r := NewRecorder(store, capturer, t.TempDir(), clock)
	wantCounts(t, r, 1, 0, 0)

	store.setFail("GetRecording", true)
	wantCounts(t, r, 0, 0, 0)
	if capturer.captures[0].closed {
		t.Fatal("an unreadable row ended the capture")
	}
	store.setFail("GetRecording", false)

	if _, err := store.CancelRecording(context.Background(), "rec"); err != nil {
		t.Fatal(err)
	}
	wantCounts(t, r, 0, 0, 0)
	if !capturer.captures[0].closed {
		t.Fatal("cancelled capture still running")
	}
	if got := store.get("rec").Status; got != StatusCancelled {
		t.Fatalf("status = %q", got)
	}
}

func TestCaptureThatEndsEarly(t *testing.T) {
	inactive := func(r *Recorder) func() bool {
		return func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return len(r.active) == 0
		}
	}
	start := func(t *testing.T, stop time.Time) (*fakeStore, *Recorder, *fakeCapture) {
		t.Helper()
		rec := dueRecording("rec")
		rec.Stop = stop
		store := newFakeStore(rec)
		capturer := &fakeCapturer{}
		r := NewRecorder(store, capturer, t.TempDir(), clock)
		if err := r.startRecording(t.Context(), &rec); err != nil {
			t.Fatal(err)
		}
		return store, r, capturer.captures[0]
	}

	t.Run("with an error fails the recording", func(t *testing.T) {
		store, _, capture := start(t, time.Now().Add(time.Hour))
		capture.exit(errBoom)
		eventually(t, "the recording to fail", func() bool {
			rec := store.get("rec")
			return rec.Status == StatusFailed && rec.LastError == "boom"
		})
	})
	t.Run("after its stop time is finished with the reason", func(t *testing.T) {
		store, r, capture := start(t, time.Now().Add(-time.Hour))
		capture.exit(errBoom)
		rec := store.get("rec")
		if rec.Status != StatusRecording {
			t.Fatalf("status = %q", rec.Status)
		}
		if err := r.finishRecording(t.Context(), &rec, false); err == nil {
			t.Fatal("an empty recording finished without an error")
		}
		if rec := store.get("rec"); rec.Status != StatusFailed || rec.LastError != "boom" {
			t.Fatalf("status %q, error %q", rec.Status, rec.LastError)
		}
	})
	t.Run("stays failed when its capture is cleaned up", func(t *testing.T) {
		store, r, capture := start(t, time.Now().Add(time.Hour))
		capture.exit(errBoom)
		eventually(t, "the capture to be dropped", inactive(r))
		// As a tick finds it between the row's update and the drop.
		r.mu.Lock()
		r.active["rec"] = capture
		r.mu.Unlock()
		if err := os.WriteFile(capture.Path(), []byte("ts"), 0o600); err != nil {
			t.Fatal(err)
		}
		r.reapStale(t.Context())
		if got := store.get("rec").Status; got != StatusFailed {
			t.Fatalf("status = %q", got)
		}
		if !inactive(r)() {
			t.Fatal("the ended capture is still held")
		}
	})
	t.Run("on a cancelled row changes nothing", func(t *testing.T) {
		store, r, capture := start(t, time.Now().Add(time.Hour))
		if _, err := store.CancelRecording(t.Context(), "rec"); err != nil {
			t.Fatal(err)
		}
		capture.exit(errBoom)
		eventually(t, "the capture to be dropped", inactive(r))
		if got := store.get("rec").Status; got != StatusCancelled {
			t.Fatalf("status = %q", got)
		}
	})
}

func TestUntitledRecordingHasAName(t *testing.T) {
	r := NewRecorder(newFakeStore(), &fakeCapturer{}, t.TempDir(), clock)
	got := filepath.Base(r.outputPath(&Recording{ID: "x", Title: "///", Start: testNow}))
	if got != "recording_200000_x.ts" {
		t.Fatalf("name = %q", got)
	}
}

// appendingCapturer is a fakeCapturer whose captures carry a file on.
type appendingCapturer struct{ fakeCapturer }

func (c *appendingCapturer) Lead() time.Duration { return 90 * time.Second }

func TestAppendingCaptureStartsEarlyAndTakesItsTail(t *testing.T) {
	rec := dueRecording("rec")
	rec.UserID, rec.ProfileID = 7, "kids"
	now := rec.Start.Add(-91 * time.Second)
	store := newFakeStore(rec)
	capturer := &appendingCapturer{fakeCapturer{content: "ts"}}
	r := NewRecorder(store, capturer, t.TempDir(), func() time.Time { return now })

	wantCounts(t, r, 0, 0, 0)
	now = rec.Start.Add(-90 * time.Second)
	wantCounts(t, r, 1, 0, 0)
	req := capturer.requests[0]
	if req.UserID != 7 || req.ProfileID != "kids" || !req.StartAt.Equal(rec.Start) {
		t.Fatalf("request = %+v", req)
	}

	now = rec.Stop
	wantCounts(t, r, 0, 0, 0)
	if capturer.captures[0].closed {
		t.Fatal("capture closed before its tail was in")
	}
	now = rec.Stop.Add(stopGrace)
	wantCounts(t, r, 0, 1, 0)

	// One that ended by itself has nothing more to wait for.
	store = newFakeStore(rec)
	r = NewRecorder(store, capturer, t.TempDir(), func() time.Time { return now })
	now = rec.Start
	wantCounts(t, r, 1, 0, 0)
	capturer.captures[1].exit(nil)
	eventually(t, "the capture to be let go", func() bool { return !r.capturing("rec") })
	now = rec.Stop
	wantCounts(t, r, 0, 1, 0)
}

func TestAppendingCaptureResumes(t *testing.T) {
	rec := dueRecording("rec")
	rec.Status, rec.Path = StatusRecording, filepath.Join(t.TempDir(), "kept.ts")
	store := newFakeStore(rec)
	capturer := &appendingCapturer{fakeCapturer{err: ErrNotReady}}
	r := NewRecorder(store, capturer, t.TempDir(), clock)

	// Another server may be the one to carry it on.
	wantCounts(t, r, 0, 0, 0)
	if got := store.get("rec"); got.Status != StatusRecording {
		t.Fatalf("recording = %+v", got)
	}

	capturer.err = nil
	wantCounts(t, r, 0, 0, 0)
	wantCounts(t, r, 0, 0, 0)
	if len(capturer.requests) != 2 || capturer.requests[1].OutputPath != rec.Path {
		t.Fatalf("requests = %+v", capturer.requests)
	}

	// Handed over: still a recording, and the next pass takes it up.
	capturer.captures[0].exit(fmt.Errorf("%w: lease lost", ErrYielded))
	eventually(t, "the capture to be let go", func() bool { return !r.capturing("rec") })
	if got := store.get("rec"); got.Status != StatusRecording {
		t.Fatalf("handed over recording = %+v", got)
	}
	wantCounts(t, r, 0, 0, 0)
	if len(capturer.captures) != 2 {
		t.Fatalf("captures = %d", len(capturer.captures))
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	capturer.err = errBoom
	r = NewRecorder(store, capturer, t.TempDir(), clock)
	if _, _, _, err := r.Process(ctx); !errors.Is(err, errBoom) {
		t.Fatalf("a pass that was stopped went on: %v", err)
	}
}

func TestCaptureSaysWhyItGotNothing(t *testing.T) {
	rec := dueRecording("rec")
	now := testNow
	store := newFakeStore(rec)
	capturer := &appendingCapturer{}
	r := NewRecorder(store, capturer, t.TempDir(), func() time.Time { return now })
	wantCounts(t, r, 1, 0, 0)
	now = rec.Stop.Add(stopGrace)
	capturer.captures[0].err = errBoom
	wantCounts(t, r, 0, 0, 1)
	if got := store.get("rec"); got.Status != StatusFailed || got.LastError != "boom" {
		t.Fatalf("recording = %+v", got)
	}
}

func TestCloseLeavesRecordingsToTheNextStart(t *testing.T) {
	store := newFakeStore(dueRecording("rec"))
	capturer := &fakeCapturer{}
	r := NewRecorder(store, capturer, t.TempDir(), clock())
	wantCounts(t, r, 1, 0, 0)

	if err := r.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the capture to be let go", func() bool { return !r.capturing("rec") })
	if got := store.get("rec"); got.Status != StatusRecording || got.LastError != "" {
		t.Fatalf("recording after Close = %+v", got)
	}
	rec := dueRecording("rec")
	if err := r.startRecording(t.Context(), &rec); !errors.Is(err, ErrNotReady) {
		t.Fatalf("a start after Close = %v", err)
	}
	if len(capturer.requests) != 1 {
		t.Fatalf("%d captures were asked for", len(capturer.requests))
	}
}
