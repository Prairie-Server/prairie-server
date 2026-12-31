package carryover

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"testing"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/tv"
)

// world is both setups and the record between them, in memory.
type world struct {
	tuners   []livetvlegacy.Tuner
	old      map[string][]livetvlegacy.Channel
	sources  []livetv.Source
	address  map[string]string
	channels map[string][]livetv.SourceChannel

	finished       bool
	copiedTuners   map[string]CopiedTuner
	copiedChannels map[string]CopiedChannel
	guideWorld

	liveOn, locked         bool
	createErr, lineupErr   error
	created, lineups, next int
}

func newWorld() *world {
	return &world{
		tuners: []livetvlegacy.Tuner{{ID: "t1", DeviceID: "10ABCDEF", BaseURL: "http://192.0.2.10", Model: "HDHR5-4US", TunerCount: 4}},
		old: map[string][]livetvlegacy.Channel{"t1": {
			{ID: "o1", TunerID: "t1", Number: "5.1", Name: "KXAS", Enabled: true, StreamURL: "http://192.0.2.10:5004/auto/v5.1"},
			{ID: "o2", TunerID: "t1", Number: "8.1", Name: "WFAA", StreamURL: "http://192.0.2.10:5004/auto/v8.1"},
			{ID: "o3", TunerID: "t1", Number: "11.1", Name: "KTVT", Enabled: true, NumberOverride: new("11"), StreamURL: "http://192.0.2.10:5004/auto/v11.1"},
		}},
		address: map[string]string{}, channels: map[string][]livetv.SourceChannel{},
		copiedTuners: map[string]CopiedTuner{}, copiedChannels: map[string]CopiedChannel{},
	}
}

func (w *world) run(t *testing.T, turningOn bool) {
	t.Helper()
	c := &Copier{Legacy: w, Sources: w, Channels: w, Guides: &w.guideWorld, Ledger: ledger{w}, Log: slog.New(slog.DiscardHandler),
		Lock:   func(context.Context) (func(), bool, error) { return func() {}, !w.locked, nil },
		LiveOn: func(context.Context) (bool, error) { return w.liveOn, nil }}
	if err := c.Run(t.Context(), turningOn); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func (w *world) ListTuners(context.Context) ([]livetvlegacy.Tuner, error) { return w.tuners, nil }
func (w *world) ListChannels(_ context.Context, id string) ([]livetvlegacy.Channel, error) {
	return w.old[id], nil
}
func (w *world) ListSources(context.Context) ([]livetv.Source, error) { return w.sources, nil }

func (w *world) source(id string) *livetv.Source {
	for i := range w.sources {
		if w.sources[i].ID == id {
			return &w.sources[i]
		}
	}
	return nil
}

func (w *world) GetSource(_ context.Context, id string) (livetv.Source, error) {
	if src := w.source(id); src != nil {
		return *src, nil
	}
	return livetv.Source{}, livetv.ErrNotFound
}

func (w *world) SourceAt(_ context.Context, address livetv.Secret) (string, error) {
	for id, at := range w.address {
		if at == address.Reveal() {
			return id, nil
		}
	}
	return "", nil
}

func (w *world) CreateSource(_ context.Context, kind tv.SourceKind, edit livetv.SourceEdit) (livetv.Source, error) {
	if w.createErr != nil {
		return livetv.Source{}, w.createErr
	}
	w.created++
	var src livetv.Source
	src.ID, src.Kind, src.Name, src.Enabled = fmt.Sprintf("s%d", w.created), kind, *edit.Name, *edit.Enabled
	src.DeviceID = edit.Config.Tuner.DeviceID
	w.sources = append(w.sources, src)
	w.address[src.ID] = edit.Config.Tuner.BaseURL.Reveal()
	return src, nil
}

func (w *world) UpdateSource(_ context.Context, id string, _ int64, edit livetv.SourceEdit) (livetv.Source, error) {
	w.address[id] = edit.Config.Tuner.BaseURL.Reveal()
	src := w.source(id)
	src.ConfigGeneration++
	return *src, nil
}

func (w *world) ApplyLineup(_ context.Context, id string, generation int64, lineup livetv.Lineup) (livetv.RefreshResult, error) {
	if src := w.source(id); src.ConfigGeneration != generation {
		return livetv.RefreshResult{}, livetv.ErrStale
	}
	if w.lineupErr != nil {
		return livetv.RefreshResult{}, w.lineupErr
	}
	w.lineups++
	for _, listed := range lineup.Channels {
		if w.at(id, listed.Number) != nil {
			continue
		}
		w.next++
		var channel livetv.SourceChannel
		channel.ID, channel.SourceID, channel.SourceChannelID = fmt.Sprintf("n%d", w.next), id, listed.Key
		channel.Number, channel.SourceNumber = listed.Number, listed.Number
		w.channels[id] = append(w.channels[id], channel)
	}
	return livetv.RefreshResult{}, nil
}

// at finds a channel by the number its tuner gives it.
func (w *world) at(sourceID, number string) *livetv.SourceChannel {
	for i := range w.channels[sourceID] {
		if w.channels[sourceID][i].SourceNumber == number {
			return &w.channels[sourceID][i]
		}
	}
	return nil
}

func (w *world) ListSourceChannels(_ context.Context, id string) ([]livetv.SourceChannel, error) {
	return append([]livetv.SourceChannel(nil), w.channels[id]...), nil
}

func (w *world) SwitchSourceChannels(_ context.Context, id string, change livetv.ChannelSwitch) (livetv.SwitchResult, error) {
	for _, channelID := range change.ChannelIDs {
		w.byID(channelID).Enabled = change.Enabled
	}
	return livetv.SwitchResult{}, nil
}

func (w *world) byID(id string) *livetv.SourceChannel {
	for _, list := range w.channels {
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
	}
	return nil
}

func (w *world) GetChannel(_ context.Context, id string) (tv.Channel, error) {
	return w.byID(id).Channel, nil
}

func (w *world) UpdateChannel(_ context.Context, in tv.Channel) (tv.Channel, error) {
	channel := w.byID(in.ID)
	channel.Channel = in
	channel.NumberOverridden = in.Number != channel.SourceNumber
	return in, nil
}

type ledger struct{ w *world }

func (l ledger) Finished(context.Context) (bool, error) { return l.w.finished, nil }
func (l ledger) Finish(context.Context) error           { l.w.finished = true; return nil }
func (l ledger) Tuners(context.Context) (map[string]CopiedTuner, error) {
	return maps.Clone(l.w.copiedTuners), nil
}
func (l ledger) SaveTuner(_ context.Context, id string, tuner CopiedTuner) error {
	l.w.copiedTuners[id] = tuner
	return nil
}
func (l ledger) Channels(context.Context) (map[string]CopiedChannel, error) {
	return maps.Clone(l.w.copiedChannels), nil
}
func (l ledger) SaveChannels(_ context.Context, channels map[string]CopiedChannel) error {
	maps.Copy(l.w.copiedChannels, channels)
	return nil
}

func (w *world) expect(t *testing.T, sourceID, listed, number string, enabled bool) {
	t.Helper()
	channel := w.at(sourceID, listed)
	if channel == nil {
		t.Fatalf("channel %s is missing", listed)
	}
	if channel.Number != number || channel.Enabled != enabled {
		t.Errorf("channel %s: number %q, enabled %v; want %q, %v", listed, channel.Number, channel.Enabled, number, enabled)
	}
}

func TestTheOldSetupIsCarriedOver(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	if len(w.sources) != 1 || w.sources[0].Name != "HDHR5-4US 10ABCDEF" || !w.sources[0].Enabled || w.address["s1"] != "http://192.0.2.10" {
		t.Fatalf("sources: %+v at %v", w.sources, w.address)
	}
	w.expect(t, "s1", "5.1", "5.1", true)
	w.expect(t, "s1", "8.1", "8.1", false)
	w.expect(t, "s1", "11.1", "11", true)
	if w.finished {
		t.Error("finished while live channels are off")
	}

	w.run(t, false)
	if w.created != 1 || w.lineups != 1 {
		t.Errorf("a second start made %d sources and passed on %d lists", w.created, w.lineups)
	}
}

func TestALaterStartPassesOnOnlyWhatChangedOnTheOldPage(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.at("s1", "5.1").Enabled = false // the new page
	w.at("s1", "5.1").Number = "50"
	w.old["t1"][1].Enabled = true // the old page
	w.old["t1"][2].NumberOverride = nil
	w.old["t1"][2].Enabled = false
	w.run(t, false)
	w.expect(t, "s1", "5.1", "50", false)
	w.expect(t, "s1", "8.1", "8.1", true)
	w.expect(t, "s1", "11.1", "11.1", false)
}

func TestAChannelOfALaterScanIsCarriedOver(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.old["t1"] = append(w.old["t1"], livetvlegacy.Channel{ID: "o4", Number: "13.1", Name: "KERA", Enabled: true, StreamURL: "http://192.0.2.10:5004/auto/v13.1"})
	w.run(t, false)
	w.expect(t, "s1", "13.1", "13.1", true)
}

func TestATunerThatMovedKeepsItsSource(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.tuners[0].BaseURL = "http://192.0.2.20"
	for i := range w.old["t1"] {
		w.old["t1"][i].StreamURL = "http://192.0.2.20:5004/auto/v" + w.old["t1"][i].Number
	}
	w.run(t, false)
	if w.created != 1 || w.address["s1"] != "http://192.0.2.20" || w.lineups != 2 {
		t.Errorf("created %d, address %q, lists %d", w.created, w.address["s1"], w.lineups)
	}
}

func TestADeletedSourceStaysDeleted(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.sources = nil
	w.run(t, true)
	if w.created != 1 || !w.finished {
		t.Errorf("created %d, finished %v", w.created, w.finished)
	}
}

func TestASourceAlreadySetUpKeepsItsChannels(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.at("s1", "5.1").Enabled = false
	w.at("s1", "8.1").Enabled = true
	clear(w.copiedTuners) // as after a restored backup, or a source made by hand
	clear(w.copiedChannels)
	w.run(t, false)
	if w.created != 1 || w.lineups != 1 {
		t.Errorf("created %d sources, passed on %d lists", w.created, w.lineups)
	}
	w.expect(t, "s1", "5.1", "5.1", false)
	w.expect(t, "s1", "8.1", "8.1", true)
}

func TestTheCopyEndsWhenLiveChannelsAreTurnedOn(t *testing.T) {
	w := newWorld()
	w.run(t, true)
	if !w.finished || !w.sources[0].Enabled {
		t.Fatalf("finished %v, source %+v", w.finished, w.sources[0])
	}
	w.old["t1"][1].Enabled = true
	w.run(t, true)
	w.expect(t, "s1", "8.1", "8.1", false)
}

func TestATunerFoundWhileLiveChannelsAreOnStaysOff(t *testing.T) {
	w := newWorld()
	w.liveOn = true
	w.run(t, false)
	if w.sources[0].Enabled {
		t.Error("the source came on by itself")
	}
}

func TestAFailedTunerIsTriedAgainAndStopsNoOther(t *testing.T) {
	w := newWorld()
	w.tuners = append([]livetvlegacy.Tuner{{ID: "t0", DeviceID: "10000000"}}, w.tuners...) // no address
	w.lineupErr = errors.New("database is away")
	w.run(t, true)
	if w.finished || w.created != 1 {
		t.Fatalf("finished %v, created %d", w.finished, w.created)
	}
	w.lineupErr = nil
	w.tuners = w.tuners[1:]
	w.run(t, true)
	w.expect(t, "s1", "11.1", "11", true)
	if !w.finished || w.created != 1 {
		t.Errorf("finished %v, created %d", w.finished, w.created)
	}
}

func TestAListHeldForAnAdministratorIsNotPassedOnAgain(t *testing.T) {
	w := newWorld()
	w.run(t, false)
	w.old["t1"] = w.old["t1"][:1]
	w.lineupErr = &livetv.HeldError{}
	w.run(t, true)
	if !w.finished {
		t.Error("a held list kept the copy open")
	}
}

func TestAnotherServersCopyIsLeftAlone(t *testing.T) {
	w := newWorld()
	w.locked = true
	w.run(t, false)
	if w.created != 0 {
		t.Error("copied without the lock")
	}
}
