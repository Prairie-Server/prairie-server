package carryover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetv/guideprovider"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
)

// Guides writes the new guide sources.
type Guides interface {
	GuideSourceAt(ctx context.Context, address livetv.Secret) (string, error)
	GetGuideSource(ctx context.Context, id string) (livetv.GuideSource, error)
	CreateGuideSource(ctx context.Context, edit livetv.GuideSourceEdit) (livetv.GuideSource, error)
	UpdateGuideSource(ctx context.Context, id string, revision int64, edit livetv.GuideSourceEdit) (livetv.GuideSource, error)
}

// CopiedGuide is the guide source an old one became and the old one's values
// when it was copied.
type CopiedGuide struct {
	SourceID string `json:"-"`
	// Config is a hash of the provider, lineup and sign-in, sealed by the
	// ledger. ConfigUnknown is set when it could not be opened again: it is
	// then not known to have changed.
	Config        string `json:"config"`
	ConfigUnknown bool   `json:"-"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
}

// Station is the provider station an old channel had, for the channel it
// became.
type Station struct {
	ChannelID string `json:"-"`
	StationID string `json:"station"`
}

// guides copies the old guide sources, and the station each old channel was
// matched to. It reports whether all of them were copied.
func (c *Copier) guides(ctx context.Context) (complete bool, err error) {
	// The stations go first: the first refresh of a source matches with them.
	if err := c.stations(ctx); err != nil {
		return false, err
	}
	sources, err := c.Legacy.ListGuideSources(ctx, false)
	if err != nil {
		return false, fmt.Errorf("read the old guide sources: %w", err)
	}
	copied, err := c.Ledger.Guides(ctx)
	if err != nil {
		return false, err
	}
	complete = true
	for _, old := range sources {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		config, name, ok := guideConfig(old)
		if !ok {
			c.Log.InfoContext(ctx, "live tv: an old guide source was never finished and is not carried over", "guide_source_id", old.ID)
			continue
		}
		previous, known := copied[old.ID]
		now := CopiedGuide{SourceID: previous.SourceID, Config: fingerprint(config), Name: name, Enabled: old.Enabled}
		if err := c.guide(ctx, old.ID, config, previous, known, now); err != nil {
			complete = false
			c.Log.WarnContext(ctx, "live tv: an old guide source was not carried over; the next start tries again",
				"guide_source_id", old.ID, "error", err)
		}
	}
	return complete, nil
}

func (c *Copier) guide(ctx context.Context, oldID string, config livetv.GuideSourceConfig, previous CopiedGuide, known bool, now CopiedGuide) error {
	if !known {
		id, err := c.Guides.GuideSourceAt(ctx, config.Location.URL)
		if err != nil {
			return err
		}
		if id == "" {
			created, err := c.Guides.CreateGuideSource(ctx, livetv.GuideSourceEdit{Name: &now.Name, Enabled: &now.Enabled, Config: &config})
			if err != nil {
				return fmt.Errorf("create the guide source: %w", err)
			}
			id = created.ID
		}
		now.SourceID = id
		return c.Ledger.SaveGuide(ctx, oldID, now)
	}

	var edit livetv.GuideSourceEdit
	if !previous.ConfigUnknown && previous.Config != now.Config {
		edit.Config = &config
	}
	if previous.Name != now.Name {
		edit.Name = &now.Name
	}
	if previous.Enabled != now.Enabled {
		edit.Enabled = &now.Enabled
	}
	if edit != (livetv.GuideSourceEdit{}) {
		current, err := c.Guides.GetGuideSource(ctx, previous.SourceID)
		if errors.Is(err, livetv.ErrNotFound) {
			return nil // deleted on the new page: it stays deleted
		}
		if err != nil {
			return err
		}
		if _, err := c.Guides.UpdateGuideSource(ctx, current.ID, current.Revision, edit); err != nil {
			return fmt.Errorf("update the guide source: %w", err)
		}
	} else if !previous.ConfigUnknown {
		return nil
	}
	return c.Ledger.SaveGuide(ctx, oldID, now)
}

// stations records the provider station of each channel that was carried
// over. An administrator may have picked it by hand on the old page.
func (c *Copier) stations(ctx context.Context) error {
	tuners, err := c.Legacy.ListTuners(ctx)
	if err != nil {
		return fmt.Errorf("read the old tuners: %w", err)
	}
	channels, err := c.Ledger.Channels(ctx)
	if err != nil {
		return err
	}
	recorded, err := c.Ledger.Stations(ctx)
	if err != nil {
		return err
	}
	changed := map[string]Station{}
	for _, tuner := range tuners {
		old, err := c.Legacy.ListChannels(ctx, tuner.ID)
		if err != nil {
			return fmt.Errorf("read the old channels: %w", err)
		}
		for _, channel := range old {
			station := Station{ChannelID: channels[channel.ID].ChannelID, StationID: strings.TrimSpace(channel.GuideStationID)}
			if station.ChannelID != "" && station != recorded[channel.ID] && (station.StationID != "" || recorded[channel.ID].StationID != "") {
				changed[channel.ID] = station
			}
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return c.Ledger.SaveStations(ctx, changed)
}

// guideConfig is the new config of an old guide source, and its name. It
// reports false for a source that was saved without its lineup or sign-in,
// or of a kind that never existed.
func guideConfig(old livetvlegacy.GuideSource) (config livetv.GuideSourceConfig, name string, ok bool) {
	value := func(key string) string { return strings.TrimSpace(old.Config[key]) }
	days, _ := strconv.Atoi(value("days")) // zero asks for the default
	name = strings.TrimSpace(old.DisplayName)
	switch old.Type {
	case livetvlegacy.GuideSourceSchedulesDirect:
		if name == "" {
			name = "Schedules Direct"
		}
		username, password, lineup := value("username"), value("password_sha1"), value("lineup")
		return guideprovider.SchedulesDirectConfig(username, password, lineup, days), name, username != "" && password != "" && lineup != ""
	case livetvlegacy.GuideSourceXMLSync:
		if name == "" {
			name = "Gracenote"
		}
		params := gracenote.GridParams{Country: value("country"), PostalCode: value("postalcode"), LineupID: value("lineup"),
			HeadendID: value("headend"), Device: value("device")}
		if params.Country == "" {
			params.Country = livetvlegacy.DefaultXMLSyncCountry
		}
		return guideprovider.GracenoteConfig(params, days), name, params.PostalCode != "" && params.LineupID != ""
	}
	return livetv.GuideSourceConfig{}, "", false
}

func fingerprint(config livetv.GuideSourceConfig) string {
	values := map[string]string{"": config.Location.URL.Reveal()}
	for name, value := range config.Headers {
		values[name] = value.Reveal()
	}
	text, _ := json.Marshal(values) // strings only: cannot fail
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}
