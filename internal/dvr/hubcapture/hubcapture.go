// Package hubcapture records Live TV channels through the live TV hub, so that a
// recording and the viewers of its channel share one connection to the source.
//
// A recording is one more direct viewer of its channel: the hub gives it the
// transport stream as the source sends it, and it is appended to one file. When
// the source breaks off, or this server restarts, the file is carried on after
// the gap. When every connection of the source is in use, viewers of one channel
// are warned, and that channel ends for the recording once they had time to
// read it. Recordings never end each other.
package hubcapture

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/prairie-server/prairie-server/internal/dvr"
	"github.com/prairie-server/prairie-server/internal/livetv"
)

const (
	// warning is how long viewers are told before their channel ends.
	warning = 30 * time.Second
	// ahead is how long before a programme its connection is first asked for:
	// the warning, and a little for the source to start.
	ahead = warning + 10*time.Second
	// lead is how long before a programme its recording is started. The recorder
	// looks once a minute, so one that starts now may be a minute late.
	lead = ahead + time.Minute
	// retry is how long a recording waits before it asks for its channel again.
	retry = 2 * time.Second
	// spare is how much later than a viewer's connection another recording's may
	// come free and still be waited for. It covers the moment a recording keeps
	// running after its programme, so that two in a row cost no viewer anything.
	spare = 20 * time.Second
	// lastCall is how much longer a channel stays, once, for viewers who came too
	// late to be told before its time was up.
	lastCall = 10 * time.Second
	// furthest is how far behind live a recording may fall before the hub breaks
	// it off, and starts it again closer to live.
	furthest = time.Minute

	packetSize = 188
)

// Hub is what a recording needs of the live TV hub.
type Hub interface {
	Join(ctx context.Context, req livetv.JoinRequest) (livetv.Attachment, error)
	Abandon(ctx context.Context, sessionID string) error
	SessionReader(ctx context.Context, sessionID string, delay livetv.StartDelay, most time.Duration) (livetv.RingReader, error)
	Ingests() []livetv.IngestStatus
}

// Config is what a Capturer works with. All but Logger is required.
type Config struct {
	Hub Hub
	// Ready reports whether this server is the one that runs live TV now. Only
	// that one can open a source.
	Ready func() bool
	// SourceOf is the source a channel is on now.
	SourceOf func(ctx context.Context, channelID string) (string, error)
	// Warn tells viewers that their channel ends at a time, for a recording.
	Warn   func(ctx context.Context, sessionIDs []string, at time.Time)
	Logger *slog.Logger
}

// Capturer records channels through the hub.
type Capturer struct {
	cfg Config

	mu     sync.Mutex
	active map[*capture]struct{}
}

var _ dvr.AppendingCapturer = (*Capturer)(nil)

// New is a Capturer.
func New(cfg Config) *Capturer {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Capturer{cfg: cfg, active: map[*capture]struct{}{}}
}

// Lead is how long before a programme its capture should start.
func (*Capturer) Lead() time.Duration { return lead }

// Start begins a capture, which asks for its channel by itself, and again
// whenever it loses it, until the programme is over.
func (c *Capturer) Start(_ context.Context, req dvr.CaptureRequest) (dvr.Capture, func(), error) {
	if !c.cfg.Ready() {
		return nil, nil, fmt.Errorf("%w: live tv runs on another server", dvr.ErrNotReady)
	}
	// The capture outlives the pass that starts it.
	ctx, cancel := context.WithCancel(context.Background())
	out := &capture{
		capturer: c, req: req, cancel: cancel, done: make(chan struct{}),
		session: "recording:" + req.ID, warned: map[string]*notice{},
		log: c.cfg.Logger.With(slog.String("component", "dvr"), slog.String("recording_id", req.ID),
			slog.String("channel_id", req.ChannelID)),
	}
	c.mu.Lock()
	c.active[out] = struct{}{}
	c.mu.Unlock()
	go out.run(ctx)
	// The hub counts the connection from the join on, so nothing is to be held.
	return out, func() {}, nil
}

// freesSoon reports whether other recordings give a connection to a source back
// by about then. A channel somebody watches too keeps its connection when its
// recordings end.
func (c *Capturer) freesSoon(mine *capture, sourceID string, by time.Time) bool {
	ending := map[string]int{}
	c.mu.Lock()
	for other := range c.active {
		if other != mine && other.source == sourceID && !other.req.StopAt.After(by.Add(spare)) {
			ending[other.req.ChannelID]++
		}
	}
	c.mu.Unlock()
	if len(ending) == 0 {
		return false
	}
	return slices.ContainsFunc(c.cfg.Hub.Ingests(), func(in livetv.IngestStatus) bool {
		n := ending[in.ChannelID]
		return n > 0 && in.SourceID == sourceID && in.Viewers <= n
	})
}

// notice is what the viewers of one channel were told.
type notice struct {
	ends time.Time
	told map[string]bool
	// late reports that the end was put off once already (lastCall).
	late bool
}

type capture struct {
	capturer *Capturer
	req      dvr.CaptureRequest
	session  string
	log      *slog.Logger
	cancel   context.CancelFunc
	done     chan struct{}

	// source is the one whose connection the capture has, "" for none. The
	// capturer's lock guards it.
	source string

	// Only run uses these until done is closed. MayEnd is called within its join.
	warned map[string]*notice
	file   *os.File
	wrote  bool
	err    error
}

func (c *capture) Path() string { return c.req.OutputPath }

func (c *capture) Done() <-chan struct{} { return c.done }

func (c *capture) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

func (c *capture) Close() error {
	c.cancel()
	<-c.done
	return nil
}

func (c *capture) run(ctx context.Context) {
	defer close(c.done)
	defer c.cancel()
	defer func() {
		c.capturer.mu.Lock()
		delete(c.capturer.active, c)
		c.capturer.mu.Unlock()
	}()
	ctx, cancel := context.WithDeadline(ctx, c.req.StopAt)
	defer cancel()

	pause(ctx, time.Until(c.req.StartAt.Add(-ahead)))
	// why is what last kept the recording from its channel.
	var why error
	for ctx.Err() == nil {
		err := c.attempt(ctx)
		if ctx.Err() != nil {
			break
		}
		if fatal := (*fileError)(nil); errors.As(err, &fatal) ||
			errors.Is(err, livetv.ErrCoordination) || errors.Is(err, livetv.ErrServerStopping) {
			why = err
			break
		}
		if err != nil && (why == nil || err.Error() != why.Error()) {
			c.log.WarnContext(ctx, "a recording has no stream", slog.Any("error", err))
		}
		why = cmp.Or(err, why)
		pause(ctx, retry)
	}
	if c.file != nil {
		if err := c.file.Close(); err != nil {
			why = errors.Join(why, &fileError{err})
		}
	}
	c.err = c.outcome(why)
}

// outcome is how the capture ended: well when it recorded anything up to its
// end, and otherwise with why.
func (c *capture) outcome(why error) error {
	fatal := (*fileError)(nil)
	switch {
	case errors.Is(why, livetv.ErrCoordination), errors.Is(why, livetv.ErrServerStopping):
		return fmt.Errorf("%w: %w", dvr.ErrYielded, why)
	case errors.As(why, &fatal):
		return fatal
	case c.wrote:
		return nil
	case sourceFull(why):
		return fmt.Errorf("every tuner was in use: %w", why)
	case why != nil:
		return fmt.Errorf("the channel gave no stream: %w", why)
	}
	return errors.New("the channel gave no stream")
}

// attempt joins the channel and records it for as long as it lasts.
func (c *capture) attempt(ctx context.Context) error {
	hub := c.capturer.cfg.Hub
	source, err := c.capturer.cfg.SourceOf(ctx, c.req.ChannelID)
	if err != nil {
		return err
	}
	// A join that fails late may have its place already.
	defer c.leave(ctx)
	attached, err := hub.Join(ctx, livetv.JoinRequest{
		SessionID: c.session, ChannelID: c.req.ChannelID, SourceID: source,
		Capabilities: asItComes(), UserID: c.req.UserID,
		Recording: true,
		MayEnd: func(ctx context.Context, channelID string, sessionIDs []string) bool {
			return c.mayEnd(ctx, source, channelID, sessionIDs)
		},
		Attached: func() { c.holds(source) },
	})
	if err != nil {
		return err
	}
	if !attached.Direct {
		return errNotDirect
	}
	c.holds(source)
	clear(c.warned)
	for {
		reader, err := hub.SessionReader(ctx, c.session, livetv.StartDelay{}, furthest)
		if err != nil {
			return err
		}
		n, err := c.copy(ctx, reader)
		reader.Close()
		if !errors.Is(err, io.EOF) {
			return err
		}
		c.log.WarnContext(ctx, "a recording's stream broke off and is carried on")
		if n == 0 {
			// Nothing came of it: do not ask in a tight loop.
			pause(ctx, retry)
		}
	}
}

var errNotDirect = errors.New("the channel cannot be recorded as it is broadcast")

func (c *capture) holds(source string) {
	c.capturer.mu.Lock()
	defer c.capturer.mu.Unlock()
	c.source = source
}

func (c *capture) leave(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := c.capturer.cfg.Hub.Abandon(ctx, c.session); err != nil {
		c.log.WarnContext(ctx, "a recording could not leave its channel", slog.Any("error", err))
	}
	c.holds("")
}

// mayEnd decides whether a channel may end now for this recording. Its viewers
// are warned first, and again whoever joined since. It answers at once: the
// recording asks again until their time is up.
func (c *capture) mayEnd(ctx context.Context, source, channelID string, sessionIDs []string) bool {
	now := time.Now()
	told := c.warned[channelID]
	// A warning that came to nothing a while ago does not count for whoever
	// watches the channel now.
	if told == nil || now.Sub(told.ends) > warning {
		ends := now.Add(warning)
		if ends.Before(c.req.StartAt) {
			ends = c.req.StartAt
		}
		if c.capturer.freesSoon(c, source, ends) {
			return false
		}
		told = &notice{ends: ends, told: map[string]bool{}}
		c.warned[channelID] = told
	}
	var tell []string
	for _, id := range sessionIDs {
		if !told.told[id] {
			tell = append(tell, id)
		}
	}
	if !now.Before(told.ends) {
		if len(tell) == 0 || told.late {
			return true
		}
		// Somebody joined since the last look. Once only, so that viewers who
		// keep coming cannot hold a recording off.
		told.late = true
		told.ends = now.Add(lastCall)
	}
	for _, id := range tell {
		told.told[id] = true
	}
	if len(tell) > 0 {
		c.capturer.cfg.Warn(ctx, tell, told.ends)
	}
	return false
}

// copy appends what a reader gives to the file, until either fails.
func (c *capture) copy(ctx context.Context, reader livetv.RingReader) (n int64, err error) {
	for {
		block, err := reader.Next(ctx)
		if err != nil {
			return n, err
		}
		if c.file == nil {
			if c.file, err = appendTo(c.req.OutputPath); err != nil {
				return n, &fileError{err}
			}
		}
		if _, err := c.file.Write(block); err != nil {
			return n, &fileError{err}
		}
		n += int64(len(block))
		c.wrote = c.wrote || len(block) > 0
	}
}

// appendTo opens a recording to carry it on. A packet that a crash cut short is
// dropped, so that what follows lines up.
func appendTo(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a library folder: media servers and shares read it too
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // a recording is media other programs read, not a secret
	if err != nil {
		return nil, err
	}
	size, err := file.Seek(0, io.SeekEnd)
	if cut := size % packetSize; err == nil && cut != 0 {
		if err = file.Truncate(size - cut); err == nil {
			_, err = file.Seek(size-cut, io.SeekStart)
		}
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// fileError is a recording that cannot be written. Asking for the channel again
// does not help.
type fileError struct{ err error }

func (e *fileError) Error() string { return "the recording could not be written: " + e.err.Error() }
func (e *fileError) Unwrap() error { return e.err }

func sourceFull(err error) bool {
	limit, ok := errors.AsType[*livetv.LimitError](err)
	return ok && limit.Scope == livetv.LimitSource
}

// asItComes takes every stream the hub can pass on unchanged.
func asItComes() livetv.ClientCapabilities {
	direct := livetv.DirectCapabilities{
		VideoCodecs:   []string{"h264", "hevc", "mpeg2video"},
		AudioCodecs:   []string{"aac", "aac_latm", "ac3", "eac3", "mp2"},
		DynamicRanges: []string{livetv.DynamicRangeHDR10, livetv.DynamicRangeHLG},
		Interlaced:    true,
	}
	return livetv.ClientCapabilities{
		VideoCodecs: direct.VideoCodecs, AudioCodecs: direct.AudioCodecs, DynamicRanges: direct.DynamicRanges,
		Direct: &direct,
	}
}

func pause(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
