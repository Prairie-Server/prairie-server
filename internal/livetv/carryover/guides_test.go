package carryover

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
)

// guideWorld is the guide half of world. Its zero value is empty.
type guideWorld struct {
	oldGuides []livetvlegacy.GuideSource
	guides    map[string]*newGuide

	copiedGuides   map[string]CopiedGuide
	copiedStations map[string]Station
	guidesFinished bool

	guideErr                     error
	createdGuides, updatedGuides int
}

type newGuide struct {
	livetv.GuideSource
	config livetv.GuideSourceConfig
}

func (g *guideWorld) ListGuideSources(context.Context, bool) ([]livetvlegacy.GuideSource, error) {
	return g.oldGuides, nil
}

func (g *guideWorld) GuideSourceAt(_ context.Context, address livetv.Secret) (string, error) {
	for id, guide := range g.guides {
		if guide.config.Location.URL.Reveal() == address.Reveal() {
			return id, nil
		}
	}
	return "", nil
}

func (g *guideWorld) GetGuideSource(_ context.Context, id string) (livetv.GuideSource, error) {
	if guide := g.guides[id]; guide != nil {
		return guide.GuideSource, nil
	}
	return livetv.GuideSource{}, livetv.ErrNotFound
}

func (g *guideWorld) CreateGuideSource(ctx context.Context, edit livetv.GuideSourceEdit) (livetv.GuideSource, error) {
	if g.guideErr != nil {
		return livetv.GuideSource{}, g.guideErr
	}
	g.createdGuides++
	guide := &newGuide{}
	guide.ID, guide.Revision = fmt.Sprintf("g%d", g.createdGuides), 1
	if g.guides == nil {
		g.guides = map[string]*newGuide{}
	}
	g.guides[guide.ID] = guide
	guide.apply(edit)
	return guide.GuideSource, nil
}

func (g *guideWorld) UpdateGuideSource(_ context.Context, id string, revision int64, edit livetv.GuideSourceEdit) (livetv.GuideSource, error) {
	guide := g.guides[id]
	if guide.Revision != revision {
		return livetv.GuideSource{}, livetv.ErrStale
	}
	g.updatedGuides++
	guide.Revision++
	guide.apply(edit)
	return guide.GuideSource, nil
}

func (n *newGuide) apply(edit livetv.GuideSourceEdit) {
	if edit.Name != nil {
		n.Name = *edit.Name
	}
	if edit.Enabled != nil {
		n.Enabled = *edit.Enabled
	}
	if edit.Config != nil {
		n.config = *edit.Config
	}
}

func (l ledger) GuidesFinished(context.Context) (bool, error) { return l.w.guidesFinished, nil }
func (l ledger) FinishGuides(context.Context) error           { l.w.guidesFinished = true; return nil }
func (l ledger) Guides(context.Context) (map[string]CopiedGuide, error) {
	return maps.Clone(l.w.copiedGuides), nil
}
func (l ledger) SaveGuide(_ context.Context, id string, guide CopiedGuide) error {
	if l.w.copiedGuides == nil {
		l.w.copiedGuides = map[string]CopiedGuide{}
	}
	l.w.copiedGuides[id] = guide
	return nil
}
func (l ledger) Stations(context.Context) (map[string]Station, error) {
	return maps.Clone(l.w.copiedStations), nil
}
func (l ledger) SaveStations(_ context.Context, stations map[string]Station) error {
	if l.w.copiedStations == nil {
		l.w.copiedStations = map[string]Station{}
	}
	maps.Copy(l.w.copiedStations, stations)
	return nil
}

const (
	oldLineupAddress  = "https://json.schedulesdirect.org/20141201/lineups/USA-OTA-75001?days=7"
	oldListingAddress = "https://tvlistings.gracenote.com/api/grid?country=USA&days=3&lineupId=USA-lineup-DEFAULT&postalCode=75001"
)

func worldWithGuides() *world {
	w := newWorld()
	w.oldGuides = []livetvlegacy.GuideSource{
		{ID: "sd", Type: livetvlegacy.GuideSourceSchedulesDirect, Enabled: true, DisplayName: "My lineup",
			Config: map[string]string{"username": "someone", "password_sha1": "hash", "lineup": "USA-OTA-75001"}},
		{ID: "xs", Type: livetvlegacy.GuideSourceXMLSync,
			Config: map[string]string{"postalcode": "75001", "lineup": "USA-lineup-DEFAULT", "days": "3"}},
		{ID: "unfinished", Type: livetvlegacy.GuideSourceSchedulesDirect, Enabled: true, Config: map[string]string{"username": "someone"}},
		{ID: "unknown", Type: "carrier_pigeon", Enabled: true},
	}
	return w
}

func TestTheOldGuideSourcesAreCarriedOver(t *testing.T) {
	w := worldWithGuides()
	w.run(t, false)
	if len(w.guides) != 2 {
		t.Fatalf("%d guide sources", len(w.guides))
	}
	lineup, listing := w.guides["g1"], w.guides["g2"]
	if lineup.Name != "My lineup" || !lineup.Enabled || lineup.config.Location.URL.Reveal() != oldLineupAddress {
		t.Errorf("Schedules Direct: %+v at %s", lineup.GuideSource, lineup.config.Location.URL.Reveal())
	}
	if lineup.config.Headers["Username"].Reveal() != "someone" || lineup.config.Headers["Password-Sha1"].Reveal() != "hash" {
		t.Error("the sign-in is not carried over")
	}
	if listing.Name != "Gracenote" || listing.Enabled || listing.config.Location.URL.Reveal() != oldListingAddress {
		t.Errorf("Gracenote: %+v at %s", listing.GuideSource, listing.config.Location.URL.Reveal())
	}
	if w.guidesFinished {
		t.Error("finished while live channels are off")
	}
	w.run(t, false)
	if w.createdGuides != 2 || w.updatedGuides != 0 {
		t.Errorf("a second start made %d sources and changed %d", w.createdGuides, w.updatedGuides)
	}
}

func TestAGuideSourceAlreadySetUpIsUsed(t *testing.T) {
	w := worldWithGuides()
	w.run(t, false)
	w.guides["g1"].Name = "Renamed"
	w.copiedGuides = nil // as after a restored backup, or a source made by hand
	w.run(t, false)
	if w.createdGuides != 2 || w.guides["g1"].Name != "Renamed" || w.copiedGuides["sd"].SourceID != "g1" {
		t.Errorf("created %d, name %q, recorded %+v", w.createdGuides, w.guides["g1"].Name, w.copiedGuides["sd"])
	}
}

func TestOnlyWhatChangedOnTheOldGuidePageIsPassedOn(t *testing.T) {
	w := worldWithGuides()
	w.run(t, false)
	w.guides["g1"].Name = "New page" // the new page
	w.oldGuides[0].Enabled = false   // the old page
	w.oldGuides[0].Config["password_sha1"] = "changed"
	w.oldGuides[1].DisplayName = "Listings"
	w.run(t, false)
	lineup, listing := w.guides["g1"], w.guides["g2"]
	if lineup.Name != "New page" || lineup.Enabled || lineup.config.Headers["Password-Sha1"].Reveal() != "changed" {
		t.Errorf("Schedules Direct: %+v", lineup.GuideSource)
	}
	if listing.Name != "Listings" || listing.config.Location.URL.Reveal() != oldListingAddress {
		t.Errorf("Gracenote: %+v", listing.GuideSource)
	}
	w.run(t, false)
	if w.updatedGuides != 2 {
		t.Errorf("%d changes passed on", w.updatedGuides)
	}
}

func TestADeletedGuideSourceStaysDeleted(t *testing.T) {
	w := worldWithGuides()
	w.run(t, false)
	delete(w.guides, "g1")
	w.oldGuides[0].Enabled = false
	w.run(t, true)
	if w.createdGuides != 2 || len(w.guides) != 1 || !w.guidesFinished {
		t.Errorf("created %d, left %d, finished %v", w.createdGuides, len(w.guides), w.guidesFinished)
	}
}

func TestAConfigThatCannotBeOpenedIsNotTakenForAChange(t *testing.T) {
	w := worldWithGuides()
	w.run(t, false)
	kept := w.copiedGuides["sd"]
	config := kept.Config
	kept.Config, kept.ConfigUnknown = "", true
	w.copiedGuides["sd"] = kept
	w.run(t, false)
	if w.updatedGuides != 0 {
		t.Error("the config was passed on again")
	}
	if now := w.copiedGuides["sd"]; now.Config != config || now.ConfigUnknown || now.SourceID != "g1" {
		t.Errorf("recorded %+v", now)
	}
}

func TestTheStationsOfOldChannelsAreRecorded(t *testing.T) {
	w := newWorld()
	w.old["t1"][0].GuideStationID = "10001"
	w.run(t, false)
	first := w.at("s1", "5.1").ID
	if len(w.copiedStations) != 1 || w.copiedStations["o1"] != (Station{ChannelID: first, StationID: "10001"}) {
		t.Fatalf("recorded %+v", w.copiedStations)
	}
	w.old["t1"][0].GuideStationID = "" // taken off on the old page
	w.old["t1"][1].GuideStationID = "10002"
	w.run(t, false)
	if w.copiedStations["o1"].StationID != "" || w.copiedStations["o2"].StationID != "10002" {
		t.Errorf("recorded %+v", w.copiedStations)
	}
}

func TestGuidesAreCarriedOverAfterTheTunersWereFinished(t *testing.T) {
	w := worldWithGuides()
	w.liveOn, w.finished = true, true // a server that was updated before
	w.run(t, false)
	if w.created != 0 || w.createdGuides != 2 || !w.guidesFinished {
		t.Fatalf("%d tuners, %d guide sources, finished %v", w.created, w.createdGuides, w.guidesFinished)
	}
	w.oldGuides[0].Enabled = false
	w.run(t, false)
	if w.updatedGuides != 0 {
		t.Error("the old page was read after the end")
	}
}

func TestAFailedGuideSourceIsTriedAgain(t *testing.T) {
	w := worldWithGuides()
	w.guideErr = errors.New("database is away")
	w.run(t, true)
	if w.guidesFinished || !w.finished {
		t.Fatalf("guides finished %v, tuners finished %v", w.guidesFinished, w.finished)
	}
	w.guideErr = nil
	w.run(t, true)
	if w.createdGuides != 2 || !w.guidesFinished {
		t.Errorf("created %d, finished %v", w.createdGuides, w.guidesFinished)
	}
}
