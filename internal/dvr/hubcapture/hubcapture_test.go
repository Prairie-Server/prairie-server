package hubcapture

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prairie-server/prairie-server/internal/dvr"
	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetv/livetvfake"
)

var errSourceFull = &livetv.LimitError{Scope: livetv.LimitSource}

// fakeHub has one connection. Its methods run on the captures' goroutines and,
// between synctest.Wait calls, on none, so it needs no lock with one capture.
type fakeHub struct {
	// watched is the channel viewers have the connection for, "" for none.
	watched string
	viewers []string
	// join is what a join gives besides that.
	join    error
	reshape bool
	// streams are what each opened reader gives, in order. The last one stays
	// open when it has been read; the others break off.
	streams [][]byte
	ingests []livetv.IngestStatus

	joins, opened int
	ended         []string
	attached      bool
	lastJoin      livetv.JoinRequest
}

func (h *fakeHub) Join(ctx context.Context, req livetv.JoinRequest) (livetv.Attachment, error) {
	h.joins++
	h.lastJoin = req
	if h.join != nil {
		return livetv.Attachment{}, h.join
	}
	if h.watched != "" {
		if !req.MayEnd(ctx, h.watched, h.viewers) {
			return livetv.Attachment{}, errSourceFull
		}
		h.ended = append(h.ended, h.watched)
		h.watched = ""
	}
	h.attached = true
	return livetv.Attachment{Direct: !h.reshape}, nil
}

func (h *fakeHub) Abandon(context.Context, string) error {
	h.attached = false
	return nil
}

func (h *fakeHub) Ingests() []livetv.IngestStatus { return h.ingests }

func (h *fakeHub) SessionReader(context.Context, string, livetv.StartDelay, time.Duration) (livetv.RingReader, error) {
	if h.opened >= len(h.streams) {
		return nil, livetv.ErrIngestEnded
	}
	reader := &fakeReader{data: h.streams[h.opened], stays: h.opened == len(h.streams)-1}
	h.opened++
	return reader, nil
}

type fakeReader struct {
	data  []byte
	stays bool
}

func (r *fakeReader) Next(ctx context.Context) ([]byte, error) {
	if data := r.data; len(data) > 0 {
		r.data = nil
		return data, nil
	}
	if r.stays {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, io.EOF
}

func (*fakeReader) Close() {}

type warned struct {
	sessions []string
	at       time.Time
}

type bench struct {
	*Capturer
	hub    *fakeHub
	ready  bool
	warned []warned
	path   string
}

func newBench(t *testing.T, hub *fakeHub) *bench {
	t.Helper()
	b := &bench{hub: hub, ready: true, path: filepath.Join(t.TempDir(), "show", "show.ts")}
	b.Capturer = New(Config{
		Hub: hub, Ready: func() bool { return b.ready },
		SourceOf: func(context.Context, string) (string, error) { return "source-1", nil },
		Warn: func(_ context.Context, sessions []string, at time.Time) {
			b.warned = append(b.warned, warned{slices.Clone(sessions), at})
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	return b
}

// start begins a programme of an hour that starts after in.
func (b *bench) start(t *testing.T, in time.Duration) dvr.Capture {
	t.Helper()
	begins := time.Now().Add(in)
	out, release, err := b.Start(t.Context(), dvr.CaptureRequest{
		ID: "7", ChannelID: "film", UserID: 1, OutputPath: b.path, StartAt: begins, StopAt: begins.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return out
}

func (b *bench) wantFile(t *testing.T, want ...[]byte) {
	t.Helper()
	got, err := os.ReadFile(b.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.Join(want, nil)) {
		t.Errorf("the file has %d bytes, want %d of what was broadcast", len(got), len(bytes.Join(want, nil)))
	}
}

// TestItRecordsUpToTheEnd: a break in the stream is carried on in one file, and
// the capture ends with its programme and gives the connection back.
func TestItRecordsUpToTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		one, two := livetvfake.Packets(3, 1), livetvfake.Packets(2, 2)
		b := newBench(t, &fakeHub{streams: [][]byte{one, two}})
		began := time.Now()
		out := b.start(t, 0)
		<-out.Done()
		if err := out.Err(); err != nil {
			t.Fatal(err)
		}
		if ran := time.Since(began); ran != time.Hour {
			t.Errorf("ran for %s, want an hour", ran)
		}
		b.wantFile(t, one, two)
		if b.hub.joins != 1 || b.hub.attached {
			t.Errorf("%d joins, attached %v; want one and left", b.hub.joins, b.hub.attached)
		}
		if req := b.hub.lastJoin; !req.Recording || req.SessionID != "recording:7" || req.SourceID != "source-1" || req.Capabilities.Direct == nil {
			t.Errorf("joined with %+v", req)
		}
	})
}

// TestItComesBackToALostChannel: a channel that ends is joined again.
func TestItComesBackToALostChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{join: livetv.ErrIngestEnded, streams: [][]byte{livetvfake.Packets(1, 1)}})
		out := b.start(t, 0)
		time.Sleep(time.Minute) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		b.hub.join = nil
		<-out.Done()
		if err := out.Err(); err != nil {
			t.Fatal(err)
		}
		b.wantFile(t, livetvfake.Packets(1, 1))
	})
}

// TestItCarriesOnAFile: after a restart the packet a crash cut short is dropped
// and the rest is kept.
func TestItCarriesOnAFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		before, after := livetvfake.Packets(2, 1), livetvfake.Packets(1, 2)
		b := newBench(t, &fakeHub{streams: [][]byte{after}})
		if err := os.MkdirAll(filepath.Dir(b.path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b.path, append(slices.Clone(before), 0x47, 1, 2), 0o600); err != nil {
			t.Fatal(err)
		}
		<-b.start(t, 0).Done()
		b.wantFile(t, before, after)
	})
}

// TestViewersAreWarnedBeforeTheirChannelEnds: a recording that is due takes the
// connection when the warning is up, which is when its programme starts.
func TestViewersAreWarnedBeforeTheirChannelEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{watched: "news", viewers: []string{"tv"}, streams: [][]byte{livetvfake.Packets(1, 1)}})
		begins := time.Now().Add(5 * time.Minute)
		out := b.start(t, 5*time.Minute)

		time.Sleep(5*time.Minute - ahead - time.Second) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if b.hub.joins != 0 {
			t.Fatal("asked for the channel too early")
		}
		time.Sleep(10 * time.Second) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if len(b.warned) != 1 || !slices.Equal(b.warned[0].sessions, []string{"tv"}) || !b.warned[0].at.Equal(begins) {
			t.Fatalf("warned %+v, want the viewer, for %s", b.warned, begins)
		}

		// Whoever joins since is told too, of the same time.
		b.hub.viewers = []string{"tv", "phone"}
		time.Sleep(10 * time.Second) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if len(b.warned) != 2 || !slices.Equal(b.warned[1].sessions, []string{"phone"}) || !b.warned[1].at.Equal(begins) {
			t.Fatalf("warned %+v, want the second viewer alone", b.warned)
		}

		time.Sleep(time.Until(begins) - time.Second) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if len(b.hub.ended) != 0 {
			t.Fatal("the channel ended before its time was up")
		}
		time.Sleep(2 * retry) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if !slices.Equal(b.hub.ended, []string{"news"}) {
			t.Errorf("ended %v, want news", b.hub.ended)
		}
		<-out.Done()
		if err := out.Err(); err != nil {
			t.Error(err)
		}
	})
}

// TestALateRecordingStillWarns: one that is due already gives the whole warning.
func TestALateRecordingStillWarns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{watched: "news", viewers: []string{"tv"}, streams: [][]byte{livetvfake.Packets(1, 1)}})
		now := time.Now()
		out := b.start(t, -time.Minute)
		time.Sleep(warning - time.Second) //nolint:forbidigo // the synctest bubble's clock, not real time
		synctest.Wait()
		if len(b.warned) != 1 || !b.warned[0].at.Equal(now.Add(warning)) || len(b.hub.ended) != 0 {
			t.Fatalf("warned %+v, ended %v", b.warned, b.hub.ended)
		}
		_ = out.Close()
		if len(b.hub.ended) != 0 {
			t.Error("a recording called off still ended the channel")
		}
	})
}

// TestAnOldWarningDoesNotCount: whoever watches long after a warning that came
// to nothing is warned again.
func TestAnOldWarningDoesNotCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{})
		c := &capture{capturer: b.Capturer, req: dvr.CaptureRequest{StartAt: time.Now()}, warned: map[string]*notice{}}
		ask := func(session string) bool { return c.mayEnd(t.Context(), "source-1", "news", []string{session}) }
		if ask("tv") {
			t.Fatal("ended without a warning")
		}
		time.Sleep(3 * warning) //nolint:forbidigo // the synctest bubble's clock, not real time
		if ask("phone") {
			t.Fatal("ended on a warning somebody else had")
		}
		time.Sleep(warning) //nolint:forbidigo // the synctest bubble's clock, not real time
		if !ask("phone") {
			t.Error("not ended after its own warning")
		}
	})
}

// TestTwoRecordingsInARowCostNoViewer: a recording waits for the connection of
// one that ends about when it starts, and takes a viewer's when none does or
// when somebody watches that one's channel too.
func TestTwoRecordingsInARowCostNoViewer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &fakeHub{ingests: []livetv.IngestStatus{{ChannelID: "film", SourceID: "source-1", Viewers: 1}}}
		b := newBench(t, hub)
		begins := time.Now().Add(warning)
		c := &capture{capturer: b.Capturer, req: dvr.CaptureRequest{StartAt: begins}, warned: map[string]*notice{}}
		other := &capture{source: "source-1", req: dvr.CaptureRequest{ChannelID: "film", StopAt: begins.Add(15 * time.Second)}}
		b.active[other] = struct{}{}

		c.mayEnd(t.Context(), "source-1", "news", []string{"tv"})
		if len(b.warned) != 0 {
			t.Errorf("warned %+v while another recording is about to end", b.warned)
		}
		hub.ingests[0].Viewers = 2
		c.mayEnd(t.Context(), "source-1", "news", []string{"tv"})
		if len(b.warned) != 1 {
			t.Errorf("warned %+v, want the viewer: the other channel is watched too", b.warned)
		}
		hub.ingests[0].Viewers = 1
		other.req.StopAt = begins.Add(time.Hour)
		c.mayEnd(t.Context(), "source-1", "sport", []string{"tv"})
		if len(b.warned) != 2 {
			t.Errorf("warned %+v, want the viewer", b.warned)
		}
	})
}

// TestALateViewerIsWarnedOnce: somebody who joins as the time runs out is told
// and given a moment, and whoever joins after that puts the end off no further.
func TestALateViewerIsWarnedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{})
		c := &capture{capturer: b.Capturer, req: dvr.CaptureRequest{StartAt: time.Now()}, warned: map[string]*notice{}}
		ask := func(sessions ...string) bool { return c.mayEnd(t.Context(), "source-1", "news", sessions) }
		ask("tv")
		time.Sleep(warning) //nolint:forbidigo // the synctest bubble's clock, not real time
		if ask("tv", "phone") {
			t.Fatal("ended on a viewer who was not told")
		}
		if len(b.warned) != 2 || !slices.Equal(b.warned[1].sessions, []string{"phone"}) || !b.warned[1].at.Equal(time.Now().Add(lastCall)) {
			t.Fatalf("warned %+v, want the late viewer alone", b.warned)
		}
		time.Sleep(lastCall) //nolint:forbidigo // the synctest bubble's clock, not real time
		if !ask("tv", "phone", "tablet") {
			t.Error("put off a second time")
		}
	})
}

// TestAFileErrorIsNotHidden: a file that could not be closed fails the capture
// whatever else went wrong, but for a server that no longer runs live TV.
func TestAFileErrorIsNotHidden(t *testing.T) {
	c := &capture{wrote: true}
	broken := &fileError{io.ErrShortWrite}
	if err := c.outcome(errors.Join(errSourceFull, broken)); !errors.Is(err, broken) {
		t.Errorf("error %v, want the file's", err)
	}
	if err := c.outcome(errors.Join(livetv.ErrCoordination, broken)); !errors.Is(err, dvr.ErrYielded) {
		t.Errorf("error %v, want the recording handed over", err)
	}
}

func TestHowACaptureFails(t *testing.T) {
	for name, tc := range map[string]struct {
		hub  *fakeHub
		want error
		text string
		// early is a capture that ends before its programme does.
		early bool
	}{
		"another server took live tv over": {hub: &fakeHub{join: livetv.ErrCoordination}, want: dvr.ErrYielded, early: true},
		"the server stops":                 {hub: &fakeHub{join: livetv.ErrServerStopping}, want: dvr.ErrYielded, early: true},
		"every tuner records":              {hub: &fakeHub{join: errSourceFull}, want: errSourceFull, text: "every tuner was in use: " + errSourceFull.Error()},
		"only a transcode is to be had":    {hub: &fakeHub{reshape: true}, want: errNotDirect},
		"a stream without a packet":        {hub: &fakeHub{streams: [][]byte{nil}}, text: "the channel gave no stream"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newBench(t, tc.hub)
				began := time.Now()
				out := b.start(t, 0)
				<-out.Done()
				err := out.Err()
				if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || (tc.text != "" && err.Error() != tc.text) {
					t.Errorf("error %v, want %v %q", err, tc.want, tc.text)
				}
				if early := time.Since(began) < time.Hour; early != tc.early {
					t.Errorf("ended early %v, want %v", early, tc.early)
				}
				if b.hub.attached {
					t.Error("still on the channel")
				}
			})
		})
	}
}

// TestAFileThatCannotBeWritten ends the capture: the channel is not the trouble.
func TestAFileThatCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, &fakeHub{streams: [][]byte{livetvfake.Packets(1, 1)}})
		if err := os.MkdirAll(b.path, 0o750); err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		out := b.start(t, 0)
		<-out.Done()
		if fatal := (*fileError)(nil); !errors.As(out.Err(), &fatal) || time.Since(began) != 0 || b.hub.attached {
			t.Errorf("error %v after %s, attached %v", out.Err(), time.Since(began), b.hub.attached)
		}
	})
}

func TestOnlyTheLiveTVServerRecords(t *testing.T) {
	b := newBench(t, &fakeHub{})
	b.ready = false
	if _, _, err := b.Start(t.Context(), dvr.CaptureRequest{}); !errors.Is(err, dvr.ErrNotReady) {
		t.Errorf("error %v, want %v", err, dvr.ErrNotReady)
	}
	if b.Lead() <= ahead {
		t.Error("a recording must be started before it first asks for its channel")
	}
}
