package livetvlegacy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/dvr"
	"github.com/prairie-server/prairie-server/internal/playback"
)

// Recorder runs FFmpeg copy-recordings for due Live TV schedules.
type Recorder struct {
	service *Service
	root    string
	inner   *dvr.Recorder
}

// NewRecorder creates a DVR recorder writing under root.
func NewRecorder(service *Service, root, ffmpegPath string) *Recorder {
	var store dvr.Store
	now := time.Now
	if service != nil {
		store = service.store
		now = func() time.Time { return service.now() }
	}
	inner := dvr.NewRecorder(store, &tunerCapturer{service: service, ffmpegPath: ffmpegPath}, root, now)
	return &Recorder{service: service, root: inner.Root(), inner: inner}
}

// Process starts due recordings, finishes elapsed ones, and fails orphans.
func (r *Recorder) Process(ctx context.Context) (started, completed, failed int, err error) {
	if r == nil || r.service == nil {
		return 0, 0, 0, ErrNotConfigured
	}
	return r.inner.Process(ctx)
}

// tunerCapturer records a channel straight from its tuner's stream URL.
type tunerCapturer struct {
	service    *Service
	ffmpegPath string
}

func (c *tunerCapturer) Start(ctx context.Context, req dvr.CaptureRequest) (dvr.Capture, func(), error) {
	ch, err := c.service.store.GetChannel(ctx, req.ChannelID)
	if err != nil {
		return nil, nil, err
	}
	if ch != nil && ch.Encrypted {
		return nil, nil, ErrChannelEncrypted
	}
	if ch == nil || strings.TrimSpace(ch.StreamURL) == "" {
		return nil, nil, fmt.Errorf("channel stream unavailable")
	}
	if err := ValidateMediaFetchURL(ch.StreamURL); err != nil {
		return nil, nil, err
	}

	// A firmware update waits for this, then looks for the stored recording.
	leave, ok := c.service.tuners.enter(ch.TunerID)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %w", dvr.ErrNotReady, ErrFirmwareUpdating)
	}
	sess, err := playback.StartLiveRecord(ctx, playback.LiveRecordOpts{
		ID:               req.ID,
		InputURL:         ch.StreamURL,
		OutputPath:       req.OutputPath,
		FFmpegPath:       c.ffmpegPath,
		SourceAudioCodec: sourceCodecsFor(*ch).Audio,
		StopAt:           req.StopAt,
	})
	if err != nil {
		leave()
		return nil, nil, err
	}
	return tunerCapture{sess}, leave, nil
}

type tunerCapture struct {
	*playback.LiveRecordSession
}

func (c tunerCapture) Path() string { return c.OutputPath }
