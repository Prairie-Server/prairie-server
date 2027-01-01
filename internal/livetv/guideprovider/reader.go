package guideprovider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/prairie-server/prairie-server/internal/guidegen"
	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
	"github.com/prairie-server/prairie-server/internal/tv"
)

const (
	requestTimeout = 2 * time.Minute
	// downloadTimeout bounds a whole lineup, which takes many requests.
	downloadTimeout = 20 * time.Minute
)

// Next reads the sources that are no provider's: an address or a file.
type Next interface {
	Open(ctx context.Context, cfg livetv.GuideSourceConfig) (io.ReadCloser, error)
}

// Channel is a live channel a lineup may have a station for.
type Channel struct {
	ID       string
	Kind     tv.SourceKind
	Number   string
	Name     string
	Callsign string
	// StationID is the provider station the channel had in the earlier Live
	// TV, "" for none.
	StationID string
	// GuideSourceID, GuideKey and GuideMatch are the channel's mapping now.
	GuideSourceID string
	GuideKey      string
	GuideMatch    livetv.GuideMatch
}

// Channels lists the live channels that are turned on.
type Channels interface {
	GuideChannels(ctx context.Context) ([]Channel, error)
}

// Sources finds the guide source an address belongs to, "" for none.
type Sources interface {
	GuideSourceAt(ctx context.Context, address livetv.Secret) (string, error)
}

// Reader opens guide sources, a provider's lineup among them.
type Reader struct {
	Next            Next
	Channels        Channels
	Sources         Sources
	SchedulesDirect guidegen.SchedulesDirectClient
	Gracenote       guidegen.GracenoteClient
	Logger          *slog.Logger
	// Now is the clock, time.Now when nil.
	Now func() time.Time
}

// New returns a Reader that asks the real providers.
func New(next Next, channels Channels, sources Sources, logger *slog.Logger) *Reader {
	return &Reader{Next: next, Channels: channels, Sources: sources, Logger: logger,
		SchedulesDirect: schedulesdirect.NewClient(&http.Client{Timeout: requestTimeout}),
		Gracenote:       gracenote.NewClient(&http.Client{Timeout: requestTimeout})}
}

// Open returns the source's XMLTV document. A provider's lineup is downloaded
// whole before Open returns.
func (r *Reader) Open(ctx context.Context, cfg livetv.GuideSourceConfig) (io.ReadCloser, error) {
	wanted, err := parse(cfg)
	if err != nil {
		return nil, r.refused(ctx, err.Error())
	}
	if wanted == nil {
		return r.Next.Open(ctx, cfg)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	sourceID, err := r.Sources.GuideSourceAt(ctx, cfg.Location.URL)
	if err != nil {
		return nil, fmt.Errorf("find the guide source: %w", err)
	}
	live, err := r.Channels.GuideChannels(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the live channels: %w", err)
	}
	channels, keep := matchable(live, sourceID)
	listing, err := r.download(ctx, wanted, channels, keep)
	if err != nil {
		return nil, r.failure(ctx, err)
	}
	var document bytes.Buffer
	if err := listing.WriteXMLTV(&document, channels); err != nil {
		return nil, err
	}
	return io.NopCloser(&document), nil
}

func (r *Reader) download(ctx context.Context, wanted *lineup, channels []guidegen.Channel, keep []string) (guidegen.Listing, error) {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	if sd := wanted.schedulesDirect; sd != nil {
		return guidegen.SchedulesDirectListing(ctx, r.SchedulesDirect, guidegen.SchedulesDirectRequest{
			Username: sd.username, PasswordSHA1: sd.passwordSHA1, LineupID: sd.id, Now: now(), Days: wanted.days,
		}, channels, keep)
	}
	return guidegen.GracenoteListing(ctx, r.Gracenote, *wanted.gracenote, now(), wanted.days, channels, keep)
}

// matchable are the channels to find a station for, and the stations that
// channels are mapped to in this source. A channel an administrator gave no
// guide, or another source's, is left out.
func matchable(live []Channel, sourceID string) (channels []guidegen.Channel, keep []string) {
	for _, ch := range live {
		here := sourceID != "" && ch.GuideSourceID == sourceID && ch.GuideKey != ""
		if here && ch.GuideMatch != livetv.GuideMatchOff {
			keep = append(keep, ch.GuideKey)
		}
		if ch.GuideMatch == livetv.GuideMatchOff || (ch.GuideMatch == livetv.GuideMatchOverride && !here) {
			continue
		}
		station := ch.StationID
		if ch.GuideMatch == livetv.GuideMatchOverride {
			station = ch.GuideKey
		}
		channels = append(channels, guidegen.Channel{
			ID: ch.ID, Number: ch.Number, Callsign: ch.Callsign, Name: ch.Name, StationID: station,
			// A playlist's numbers are its own, not a broadcaster's.
			NameOnly: ch.Kind != tv.SourceKindTuner,
		})
	}
	return channels, keep
}

// failure turns a provider's error into one a refresh reports. A request's
// error names its address, which holds the postal code, so only its cause is
// logged.
func (r *Reader) failure(ctx context.Context, err error) error {
	if request, ok := errors.AsType[*guidegen.RequestError](err); ok {
		return r.refused(ctx, request.Message)
	}
	if ctx.Err() == nil {
		cause := "the provider's answer was not usable"
		if request, ok := errors.AsType[*url.Error](err); ok {
			cause = request.Err.Error()
		}
		r.Logger.WarnContext(ctx, "live tv: a guide provider could not be read", "cause", cause)
	}
	return livetv.ErrUpstreamUnavailable
}

func (r *Reader) refused(ctx context.Context, reason string) error {
	r.Logger.WarnContext(ctx, "live tv: a guide provider refused the lineup", "reason", reason)
	return livetv.ErrUpstreamDenied
}
