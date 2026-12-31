// Package carryover copies the Live TV setup of Prairie's earlier Live TV
// (internal/livetvlegacy) into the sources and channels of internal/livetv,
// by itself when the server starts, so an update loses nobody's tuners,
// channel numbers, channel choices or guide sources.
//
// It only reads the old tables. It remembers the values it copied, and a
// later run passes on what changed in the old setup since then: a value
// changed on the new page only is left alone. The copying stops for good
// once live channels are turned on, when the new setup is the one in use.
package carryover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetv/ingest"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/tv"
)

// Legacy reads the old setup.
type Legacy interface {
	ListTuners(ctx context.Context) ([]livetvlegacy.Tuner, error)
	ListChannels(ctx context.Context, tunerID string) ([]livetvlegacy.Channel, error)
	ListGuideSources(ctx context.Context, enabledOnly bool) ([]livetvlegacy.GuideSource, error)
}

// Sources writes the new one.
type Sources interface {
	ListSources(ctx context.Context) ([]livetv.Source, error)
	GetSource(ctx context.Context, id string) (livetv.Source, error)
	SourceAt(ctx context.Context, address livetv.Secret) (string, error)
	CreateSource(ctx context.Context, kind tv.SourceKind, edit livetv.SourceEdit) (livetv.Source, error)
	UpdateSource(ctx context.Context, id string, revision int64, edit livetv.SourceEdit) (livetv.Source, error)
	ApplyLineup(ctx context.Context, sourceID string, generation int64, lineup livetv.Lineup) (livetv.RefreshResult, error)
	ListSourceChannels(ctx context.Context, sourceID string) ([]livetv.SourceChannel, error)
	SwitchSourceChannels(ctx context.Context, sourceID string, change livetv.ChannelSwitch) (livetv.SwitchResult, error)
}

// Channels writes a channel's number.
type Channels interface {
	GetChannel(ctx context.Context, id string) (tv.Channel, error)
	UpdateChannel(ctx context.Context, in tv.Channel) (tv.Channel, error)
}

// Ledger is the record of what was copied.
type Ledger interface {
	Finished(ctx context.Context) (bool, error)
	Finish(ctx context.Context) error
	Tuners(ctx context.Context) (map[string]CopiedTuner, error)
	SaveTuner(ctx context.Context, legacyID string, copied CopiedTuner) error
	Channels(ctx context.Context) (map[string]CopiedChannel, error)
	SaveChannels(ctx context.Context, copied map[string]CopiedChannel) error
	GuidesFinished(ctx context.Context) (bool, error)
	FinishGuides(ctx context.Context) error
	Guides(ctx context.Context) (map[string]CopiedGuide, error)
	SaveGuide(ctx context.Context, legacyID string, copied CopiedGuide) error
	Stations(ctx context.Context) (map[string]Station, error)
	SaveStations(ctx context.Context, stations map[string]Station) error
}

// CopiedTuner is the source an old tuner became and the tuner's values when
// it was copied.
type CopiedTuner struct {
	SourceID string `json:"-"`
	// Address is sealed by the ledger. AddressUnknown is set when it could
	// not be opened again: it is then not known to have changed.
	Address        string `json:"address"`
	AddressUnknown bool   `json:"-"`
	DeviceID       string `json:"device_id"`
	// Lineup is a hash of the channel list last passed on, "" while none was.
	Lineup string `json:"lineup"`
	// KeepChannels is set for a source an administrator had already set up
	// with channels turned on: those choices are theirs, not the old page's.
	KeepChannels bool `json:"keep_channels"`
}

// CopiedChannel is the channel an old one became and the choices an
// administrator had made on the old page when it was copied.
type CopiedChannel struct {
	ChannelID string `json:"-"`
	Enabled   bool   `json:"enabled"`
	Number    string `json:"number"`
}

// Copier runs the copy.
type Copier struct {
	Legacy   Legacy
	Sources  Sources
	Channels Channels
	Guides   Guides
	Ledger   Ledger
	// Lock takes the copy for this server; false when another has it.
	Lock func(ctx context.Context) (release func(), taken bool, err error)
	// LiveOn reports whether live channels are on.
	LiveOn func(ctx context.Context) (bool, error)
	Log    *slog.Logger
}

// Run copies what is new or changed in the old setup. turningOn says that an
// administrator has just turned live channels on, which makes it the last
// run. A tuner or guide source that cannot be copied is logged and tried again by the next
// run; it does not stop the others.
func (c *Copier) Run(ctx context.Context, turningOn bool) error {
	release, taken, err := c.Lock(ctx)
	if err != nil || !taken {
		return err
	}
	defer release()
	liveOn, err := c.LiveOn(ctx)
	if err != nil {
		return err
	}
	last := liveOn || turningOn
	tunersDone, err := c.Ledger.Finished(ctx)
	if err != nil {
		return err
	}
	if !tunersDone {
		// Live channels that are already on are in use: a tuner that
		// appears among them by itself could take one from a recording of
		// the old system, so an administrator turns it on.
		if tunersDone, err = c.tuners(ctx, turningOn || !liveOn); err != nil {
			return err
		}
		if tunersDone && last {
			if err := c.Ledger.Finish(ctx); err != nil {
				return err
			}
		}
	}
	if finished, err := c.Ledger.GuidesFinished(ctx); err != nil || finished {
		return err
	}
	guidesDone, err := c.guides(ctx)
	if err != nil {
		return err
	}
	if tunersDone && guidesDone && last {
		return c.Ledger.FinishGuides(ctx)
	}
	return nil
}

// tuners copies the old tuners and their channels. It reports whether all of
// them were copied.
func (c *Copier) tuners(ctx context.Context, enable bool) (complete bool, err error) {
	tuners, err := c.Legacy.ListTuners(ctx)
	if err != nil {
		return false, fmt.Errorf("read the old tuners: %w", err)
	}
	copiedTuners, err := c.Ledger.Tuners(ctx)
	if err != nil {
		return false, err
	}
	copiedChannels, err := c.Ledger.Channels(ctx)
	if err != nil {
		return false, err
	}
	complete = true
	for _, tuner := range tuners {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		previous, known := copiedTuners[tuner.ID]
		run := tunerRun{Copier: c, tuner: tuner, copied: previous, known: known, channels: copiedChannels, enable: enable}
		if err := run.do(ctx); err != nil {
			complete = false
			c.Log.WarnContext(ctx, "live tv: an old tuner was not carried over; the next start tries again",
				"tuner_id", tuner.ID, "error", err)
		}
	}
	return complete, nil
}

var errNoAddress = errors.New("the old tuner has no address")

// tunerRun is the copy of one tuner.
type tunerRun struct {
	*Copier
	tuner    livetvlegacy.Tuner
	copied   CopiedTuner
	known    bool
	channels map[string]CopiedChannel
	enable   bool
}

func (r *tunerRun) do(ctx context.Context) error {
	address := strings.TrimSpace(r.tuner.BaseURL)
	if address == "" {
		return errNoAddress // a restored backup holds no addresses until the next scan
	}
	old, err := r.Legacy.ListChannels(ctx, r.tuner.ID)
	if err != nil {
		return fmt.Errorf("read the old channels: %w", err)
	}
	src, applyLineup, err := r.source(ctx, address)
	if errors.Is(err, livetv.ErrNotFound) && r.known {
		return nil // deleted on the new page: it stays deleted
	}
	if err != nil {
		return err
	}
	if err := r.lineup(ctx, src, address, old, applyLineup); err != nil {
		return err
	}
	return r.choices(ctx, src.ID, old)
}

// source finds or creates the tuner's source and brings its address up to
// date. It reports whether the old channel list must be passed on even if it
// did not change.
func (r *tunerRun) source(ctx context.Context, address string) (livetv.Source, bool, error) {
	config := livetv.SourceConfig{Tuner: &livetv.TunerConfig{BaseURL: livetv.NewSecret(address), DeviceID: r.tuner.DeviceID}}
	if r.known {
		src, err := r.Sources.GetSource(ctx, r.copied.SourceID)
		if err != nil {
			return livetv.Source{}, false, err
		}
		if r.copied.AddressUnknown || (r.copied.Address == address && r.copied.DeviceID == r.tuner.DeviceID) {
			return src, false, nil
		}
		if src, err = r.Sources.UpdateSource(ctx, src.ID, src.Revision, livetv.SourceEdit{Config: &config}); err != nil {
			return livetv.Source{}, false, fmt.Errorf("update the source: %w", err)
		}
		r.copied.Address, r.copied.DeviceID, r.copied.Lineup = address, r.tuner.DeviceID, ""
		return src, true, r.Ledger.SaveTuner(ctx, r.tuner.ID, r.copied)
	}

	src, found, err := r.existing(ctx, address)
	if err != nil {
		return livetv.Source{}, false, err
	}
	r.copied = CopiedTuner{Address: address, DeviceID: r.tuner.DeviceID}
	empty := true
	if found {
		channels, err := r.Sources.ListSourceChannels(ctx, src.ID)
		if err != nil {
			return livetv.Source{}, false, err
		}
		empty = len(channels) == 0
		for _, channel := range channels {
			r.copied.KeepChannels = r.copied.KeepChannels || channel.Enabled
		}
		if !empty {
			// Its own refreshes keep its list; only a later change to the
			// old one is news to it.
			r.copied.Lineup = adopted
		}
	} else {
		src, err = r.Sources.CreateSource(ctx, tv.SourceKindTuner, livetv.SourceEdit{
			Name: new(sourceName(r.tuner)), Enabled: new(r.enable), Config: &config,
			// The longest there is: a channel missing from a scan keeps its
			// number and its place, as it did on the old page.
			RemoveUnlistedAfterDays: new(livetv.MaxRemoveUnlistedAfterDays),
		})
		if err != nil {
			return livetv.Source{}, false, fmt.Errorf("create the source: %w", err)
		}
	}
	r.copied.SourceID = src.ID
	// Saved before the channels are, so a run that stops here goes on with
	// this source.
	return src, empty, r.Ledger.SaveTuner(ctx, r.tuner.ID, r.copied)
}

// adopted stands for the list a source already had when it was found.
const adopted = "adopted"

// existing finds the source an administrator already made of the tuner.
func (r *tunerRun) existing(ctx context.Context, address string) (livetv.Source, bool, error) {
	if r.tuner.DeviceID != "" {
		sources, err := r.Sources.ListSources(ctx)
		if err != nil {
			return livetv.Source{}, false, err
		}
		for _, src := range sources {
			if src.Kind == tv.SourceKindTuner && strings.EqualFold(src.DeviceID, r.tuner.DeviceID) {
				return src, true, nil
			}
		}
	}
	id, err := r.Sources.SourceAt(ctx, livetv.NewSecret(address))
	if err != nil || id == "" {
		return livetv.Source{}, false, err
	}
	src, err := r.Sources.GetSource(ctx, id)
	return src, err == nil, err
}

// lineup passes the old channel list on when it changed.
func (r *tunerRun) lineup(ctx context.Context, src livetv.Source, address string, old []livetvlegacy.Channel, force bool) error {
	if len(old) == 0 {
		return nil // never scanned: the source's own refresh reads the device
	}
	hash := lineupHash(r.tuner, old)
	if r.copied.Lineup == adopted && !force {
		r.copied.Lineup = hash
		return r.Ledger.SaveTuner(ctx, r.tuner.ID, r.copied)
	}
	if hash == r.copied.Lineup && !force {
		return nil
	}
	stored := make([]ingest.StoredTunerChannel, 0, len(old))
	for _, channel := range old {
		name := channel.Name
		if name == "" {
			name = channel.Callsign
		}
		stored = append(stored, ingest.StoredTunerChannel{Number: channel.Number, Name: name, URL: channel.StreamURL,
			VideoCodec: channel.VideoCodec, AudioCodec: channel.AudioCodec, Encrypted: channel.Encrypted})
	}
	lineup, err := ingest.StoredTunerLineup(ctx, address, stored)
	if err != nil {
		return fmt.Errorf("read the old channel list: %w", err)
	}
	if len(lineup.Channels) == 0 {
		return fmt.Errorf("none of the %d old channels can be carried over", len(old))
	}
	lineup.Capacity, lineup.DeviceID = r.tuner.TunerCount, r.tuner.DeviceID
	if _, err := r.Sources.ApplyLineup(ctx, src.ID, src.ConfigGeneration, lineup); err != nil {
		if _, held := errors.AsType[*livetv.HeldError](err); !held {
			return fmt.Errorf("add the channels: %w", err)
		}
		// The source holds a list that lost most of its channels until an
		// administrator accepts it, and says so on its page.
		r.Log.InfoContext(ctx, "live tv: the old channel list shrank and is held for an administrator", "source_id", src.ID)
	}
	r.copied.Lineup = hash
	return r.Ledger.SaveTuner(ctx, r.tuner.ID, r.copied)
}

// choices passes on which channels are on and the numbers an administrator
// gave them.
func (r *tunerRun) choices(ctx context.Context, sourceID string, old []livetvlegacy.Channel) error {
	if len(old) == 0 {
		return nil
	}
	current, err := r.Sources.ListSourceChannels(ctx, sourceID)
	if err != nil {
		return err
	}
	byKey := make(map[string]livetv.SourceChannel, len(current))
	for _, channel := range current {
		byKey[channel.SourceChannelID] = channel
	}
	save := map[string]CopiedChannel{}
	var on, off []string
	for _, channel := range old {
		key := livetv.BoundKey(strings.TrimSpace(channel.Number))
		target, ok := byKey[key]
		if !ok {
			continue // not listed: a later run finds it
		}
		delete(byKey, key) // the first of two old rows with one number is the channel
		before, known := r.channels[channel.ID]
		// A source made anew after a restore has other channels than the
		// ones recorded.
		known = known && before.ChannelID == target.ID
		now := CopiedChannel{ChannelID: target.ID, Enabled: channel.Enabled}
		if channel.NumberOverride != nil {
			now.Number = strings.TrimSpace(*channel.NumberOverride)
		}
		if known && before == now {
			continue
		}
		if err := r.number(ctx, target, before.Number, now.Number, known); err != nil {
			return fmt.Errorf("set the number of channel %s: %w", target.ID, err)
		}
		switch {
		case known && before.Enabled == now.Enabled, !known && r.copied.KeepChannels, target.Enabled == now.Enabled:
		case now.Enabled:
			on = append(on, target.ID)
		case known:
			off = append(off, target.ID)
		}
		save[channel.ID] = now
	}
	for _, change := range []livetv.ChannelSwitch{{Enabled: true, ChannelIDs: on}, {ChannelIDs: off}} {
		if len(change.ChannelIDs) == 0 {
			continue
		}
		if _, err := r.Sources.SwitchSourceChannels(ctx, sourceID, change); err != nil {
			return fmt.Errorf("turn channels on or off: %w", err)
		}
	}
	if len(save) == 0 {
		return nil
	}
	return r.Ledger.SaveChannels(ctx, save)
}

// number gives a channel the number it had on the old page.
func (r *tunerRun) number(ctx context.Context, target livetv.SourceChannel, before, now string, known bool) error {
	switch {
	case known && before == now, !known && (now == "" || target.NumberOverridden):
		return nil
	case now == "":
		now = target.SourceNumber // cleared on the old page: the tuner's own again
	}
	if err := tv.ValidateChannelNumber(now); err != nil {
		r.Log.WarnContext(ctx, "live tv: an old channel number cannot be used and was left out", "channel_id", target.ID)
		return nil //nolint:nilerr // no later run could use it either
	}
	channel, err := r.Channels.GetChannel(ctx, target.ID)
	if err != nil || channel.Number == now {
		return err
	}
	channel.Number = now
	_, err = r.Channels.UpdateChannel(ctx, channel)
	return err
}

func sourceName(tuner livetvlegacy.Tuner) string {
	name := []rune(strings.TrimSpace(strings.TrimSpace(tuner.Model) + " " + strings.TrimSpace(tuner.DeviceID)))
	if len(name) == 0 {
		return "HDHomeRun"
	}
	return string(name[:min(len(name), 200)])
}

// lineupHash tells one channel list from another. Addresses are left out: a
// new one comes with a new tuner address, which passes the list on anyway.
func lineupHash(tuner livetvlegacy.Tuner, channels []livetvlegacy.Channel) string {
	list := make([][6]string, 0, len(channels))
	for _, c := range channels {
		list = append(list, [6]string{c.Number, c.Name, c.Callsign, c.VideoCodec, c.AudioCodec, fmt.Sprint(c.Encrypted)})
	}
	encoded, _ := json.Marshal(struct {
		Tuners   int
		Channels [][6]string
	}{tuner.TunerCount, list}) // strings and a number always encode
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
