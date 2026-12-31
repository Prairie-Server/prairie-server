package dvr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// stopGrace is how long a capture may outlive its recording before it ends
// itself, in case no pass came round to finish it.
const stopGrace = 15 * time.Second

// Recorder captures due recordings to files.
type Recorder struct {
	store    Store
	capturer Capturer
	root     string
	now      func() time.Time

	mu       sync.Mutex
	active   map[string]Capture
	stopping map[string]struct{}
	closing  bool
}

// NewRecorder creates a recorder writing under root.
func NewRecorder(store Store, capturer Capturer, root string, now func() time.Time) *Recorder {
	if root == "" {
		root = filepath.Join(os.TempDir(), "prairie-dvr")
	}
	if now == nil {
		now = time.Now
	}
	return &Recorder{
		store:    store,
		capturer: capturer,
		root:     root,
		now:      now,
		active:   map[string]Capture{},
		stopping: map[string]struct{}{},
	}
}

// Root is the folder recordings are written under.
func (r *Recorder) Root() string {
	return r.root
}

// Process starts due recordings, finishes elapsed ones, and fails orphans.
func (r *Recorder) Process(ctx context.Context) (started, completed, failed int, err error) {
	if r == nil || r.store == nil {
		return 0, 0, 0, ErrNotConfigured
	}
	now := r.now()
	lead, appends := r.appending()

	// Only what is not over: the finished ones pile up for years.
	var recordings []Recording
	for _, status := range []string{StatusRecording, StatusScheduled} {
		listed, listErr := r.store.ListRecordings(ctx, status)
		if listErr != nil {
			return 0, 0, 0, listErr
		}
		recordings = append(recordings, listed...)
	}

	for i := range recordings {
		rec := recordings[i]
		switch rec.Status {
		case StatusScheduled:
			if !rec.Start.Add(-lead).After(now) && rec.Stop.After(now) {
				startErr := r.startRecording(ctx, &rec)
				if errors.Is(startErr, ErrNotReady) {
					// The source is back in a few minutes; the next pass tries again.
					slog.InfoContext(ctx, "livetv dvr start waits for its source",
						"recording_id", rec.ID, "reason", startErr)
					continue
				}
				if startErr != nil {
					slog.WarnContext(ctx, "livetv dvr start failed",
						"recording_id", rec.ID, "error", startErr)
					rec.Status = StatusFailed
					rec.LastError = startErr.Error()
					if _, updErr := r.store.UpdateRecording(ctx, &rec); updErr != nil {
						return started, completed, failed, updErr
					}
					failed++
					continue
				}
				started++
			} else if !rec.Stop.After(now) {
				rec.Status = StatusFailed
				rec.LastError = "recording window elapsed before recorder could start"
				if _, updErr := r.store.UpdateRecording(ctx, &rec); updErr != nil {
					return started, completed, failed, updErr
				}
				failed++
			}
		case StatusRecording:
			if appends && rec.Stop.After(now) {
				if resumeErr := r.resumeRecording(ctx, &rec); resumeErr != nil {
					return started, completed, failed, resumeErr
				}
				continue
			}
			if appends && rec.Stop.Add(stopGrace).After(now) && r.capturing(rec.ID) {
				continue // still taking down the end
			}
			if !rec.Stop.After(now) {
				if finishErr := r.finishRecording(ctx, &rec, false); finishErr != nil {
					slog.WarnContext(ctx, "livetv dvr finish failed",
						"recording_id", rec.ID, "error", finishErr)
					failed++
					continue
				}
				completed++
			}
		}
	}

	// Cancelled/failed while still holding a capture.
	r.reapStale(ctx)
	return started, completed, failed, nil
}

// appending reports whether captures add to the file a recording already has,
// and how long before its start a recording is captured then.
func (r *Recorder) appending() (lead time.Duration, ok bool) {
	capturer, ok := r.capturer.(AppendingCapturer)
	if !ok {
		return 0, false
	}
	return capturer.Lead(), true
}

func (r *Recorder) capturing(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.active[id]
	return ok
}

// resumeRecording carries on a recording that nothing on this server captures:
// the server restarted, or another one handed it over. A failure to is not the
// recording's while there is time left, since its file may hold most of it.
func (r *Recorder) resumeRecording(ctx context.Context, rec *Recording) error {
	if r.capturing(rec.ID) {
		return nil
	}
	err := r.startRecording(ctx, rec)
	if err != nil && ctx.Err() != nil {
		return err
	}
	if err != nil {
		slog.WarnContext(ctx, "livetv dvr resume failed, trying again on the next pass",
			"recording_id", rec.ID, "error", err)
	}
	return nil
}

func (r *Recorder) startRecording(ctx context.Context, rec *Recording) error {
	r.mu.Lock()
	_, exists := r.active[rec.ID]
	closing := r.closing
	r.mu.Unlock()
	if exists {
		return nil
	}
	if closing {
		return fmt.Errorf("%w: the server is stopping", ErrNotReady)
	}

	outPath := rec.Path
	if outPath == "" {
		outPath = r.outputPath(rec)
	}
	sess, release, err := r.capturer.Start(ctx, CaptureRequest{
		ID:         rec.ID,
		ChannelID:  rec.ChannelID,
		UserID:     rec.UserID,
		ProfileID:  rec.ProfileID,
		OutputPath: outPath,
		StartAt:    rec.Start,
		StopAt:     rec.Stop.Add(stopGrace),
	})
	if err != nil {
		return err
	}
	// Held until the recording is stored, where the backend looks for it.
	defer release()

	r.mu.Lock()
	r.active[rec.ID] = sess
	r.mu.Unlock()

	rec.Status = StatusRecording
	rec.Path = outPath
	rec.LastError = ""
	if _, err := r.store.UpdateRecording(ctx, rec); err != nil {
		_ = sess.Close()
		r.mu.Lock()
		delete(r.active, rec.ID)
		r.mu.Unlock()
		return err
	}

	go func(id string) { //nolint:gosec // G118: the capture outlives the scheduler tick that started it.
		<-sess.Done()
		r.mu.Lock()
		_, stopping := r.stopping[id]
		closing := r.closing
		r.mu.Unlock()
		if stopping {
			return // finishRecording lets go of it
		}
		if closing || sess.Err() == nil || errors.Is(sess.Err(), ErrYielded) {
			r.drop(id, sess)
			return
		}
		bg := context.Background()
		existing, getErr := r.store.GetRecording(bg, id)
		if getErr == nil && existing != nil && existing.Status == StatusRecording {
			if !time.Now().Before(existing.Stop) {
				return // kept for finishRecording, which says why it failed
			}
			existing.Status = StatusFailed
			existing.LastError = sess.Err().Error()
			_, _ = r.store.UpdateRecording(bg, existing)
		}
		// Only now, so that no tick takes the recording for one to resume.
		r.drop(id, sess)
	}(rec.ID)

	slog.InfoContext(ctx, "livetv dvr recording started",
		"recording_id", rec.ID, "path", outPath)
	return nil
}

// Close ends every capture and leaves its recording as it is, for the next
// start to resume. Process must not be running, and starts nothing afterwards.
func (r *Recorder) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closing = true
	held := maps.Clone(r.active)
	r.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var ending sync.WaitGroup
		for _, sess := range held {
			ending.Add(1)
			go func() {
				defer ending.Done()
				_ = sess.Close()
			}()
		}
		ending.Wait()
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// drop lets go of a capture, unless the recording has another by now.
func (r *Recorder) drop(id string, sess Capture) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active[id] == sess {
		delete(r.active, id)
	}
}

func (r *Recorder) finishRecording(ctx context.Context, rec *Recording, cancel bool) error {
	r.mu.Lock()
	sess := r.active[rec.ID]
	r.stopping[rec.ID] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.stopping, rec.ID)
		delete(r.active, rec.ID)
		r.mu.Unlock()
	}()

	if sess != nil {
		_ = sess.Close()
	}

	path := rec.Path
	if path == "" && sess != nil {
		path = sess.Path()
	}
	rec.Path = path

	if cancel {
		rec.Status = StatusCancelled
		_, err := r.store.UpdateRecording(ctx, rec)
		return err
	}

	info, statErr := os.Stat(path)
	if statErr != nil || info.Size() == 0 {
		rec.Status = StatusFailed
		switch {
		case sess != nil && sess.Err() != nil:
			rec.LastError = sess.Err().Error()
		case statErr != nil:
			rec.LastError = statErr.Error()
		default:
			rec.LastError = "recording file empty"
		}
		if _, err := r.store.UpdateRecording(ctx, rec); err != nil {
			return err
		}
		return fmt.Errorf("recording file missing or empty")
	}

	rec.Status = StatusCompleted
	rec.LastError = ""
	_, err := r.store.UpdateRecording(ctx, rec)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "livetv dvr recording completed",
		"recording_id", rec.ID, "path", path, "bytes", info.Size())
	return nil
}

func (r *Recorder) reapStale(ctx context.Context) {
	r.mu.Lock()
	held := maps.Clone(r.active)
	r.mu.Unlock()
	for id, sess := range held {
		rec, err := r.store.GetRecording(ctx, id)
		if err != nil || rec == nil {
			continue
		}
		if rec.Status == StatusCancelled || rec.Status == StatusFailed || rec.Status == StatusCompleted {
			select {
			case <-sess.Done():
				// It ended by itself, and the row says how already.
				r.drop(id, sess)
				continue
			default:
			}
			_ = r.finishRecording(ctx, rec, rec.Status == StatusCancelled)
		}
	}
}

func (r *Recorder) outputPath(rec *Recording) string {
	day := rec.Start.UTC().Format("2006-01-02")
	stamp := rec.Start.UTC().Format("150405")
	title := sanitizeFilename(rec.Title)
	if title == "" {
		title = "recording"
	}
	name := fmt.Sprintf("%s_%s_%s.ts", title, stamp, shortID(rec.ID))
	return filepath.Join(r.root, day, name)
}

var nonFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = nonFileChars.ReplaceAllString(name, "_")
	name = strings.Trim(name, "._-")
	if len(name) > 80 {
		name = name[:80]
	}
	return name
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}
