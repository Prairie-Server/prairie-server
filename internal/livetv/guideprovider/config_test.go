package guideprovider

import (
	"errors"
	"testing"

	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

func addressed(address string, headers map[string]string) livetv.GuideSourceConfig {
	cfg := livetv.GuideSourceConfig{Location: livetv.Location{URL: livetv.NewSecret(address)}, Headers: map[string]livetv.Secret{}}
	for name, value := range headers {
		cfg.Headers[name] = livetv.NewSecret(value)
	}
	return cfg
}

func TestALineupIsReadBackFromItsConfig(t *testing.T) {
	got, err := parse(SchedulesDirectConfig("someone", "hash", "USA/OTA 75001", 5))
	if err != nil || got == nil || got.schedulesDirect == nil {
		t.Fatalf("Schedules Direct: %+v, %v", got, err)
	}
	if *got.schedulesDirect != (schedulesDirectLineup{username: "someone", passwordSHA1: "hash", id: "USA/OTA 75001"}) || got.days != 5 {
		t.Errorf("Schedules Direct: %+v, %d days", *got.schedulesDirect, got.days)
	}

	params := gracenote.GridParams{Country: "USA", PostalCode: "75001", LineupID: "USA-lineup-DEFAULT", HeadendID: "lineup", Device: "-"}
	got, err = parse(GracenoteConfig(params, 0))
	if err != nil || got == nil || got.gracenote == nil {
		t.Fatalf("Gracenote: %+v, %v", got, err)
	}
	if *got.gracenote != params || got.days != defaultDays {
		t.Errorf("Gracenote: %+v, %d days", *got.gracenote, got.days)
	}
}

func TestDaysAreBounded(t *testing.T) {
	for given, want := range map[int]int{-1: defaultDays, 0: defaultDays, 3: 3, 21: maxDays} {
		if got := boundedDays(given); got != want {
			t.Errorf("%d days became %d, want %d", given, got, want)
		}
	}
}

func TestAPasswordTypedInByHandIsHashed(t *testing.T) {
	got, err := parse(addressed(schedulesdirect.DefaultBaseURL+"/lineups/X", map[string]string{"username": "someone", "PASSWORD": "secret"}))
	if err != nil || got == nil || got.schedulesDirect.passwordSHA1 != schedulesdirect.HashPassword("secret") {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestOtherAddressesAreNoLineup(t *testing.T) {
	for _, address := range []string{"", "://", "https://example.com/guide.xml", schedulesdirect.DefaultBaseURL + "/status",
		"https://example.com/20141201/lineups/X", gracenote.DefaultBaseURL + "/other"} {
		if got, err := parse(addressed(address, nil)); got != nil || err != nil {
			t.Errorf("%q: %+v, %v", address, got, err)
		}
	}
}

func TestAnUnfinishedLineupIsRefused(t *testing.T) {
	for _, address := range []string{schedulesdirect.DefaultBaseURL + "/lineups/X", schedulesdirect.DefaultBaseURL + "/lineups/",
		gracenote.DefaultBaseURL + "/api/grid?postalCode=75001"} {
		if _, err := parse(addressed(address, nil)); !errors.Is(err, errIncomplete) {
			t.Errorf("%q: %v", address, err)
		}
	}
}
