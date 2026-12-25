package livetv

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetv/hdhomerun"
)

// firmwareFixture is a service with one stored tuner and a device whose answers
// a test can change through client.
type firmwareFixture struct {
	service *Service
	store   *memoryStore
	client  *fakeHDHRClient
	info    *hdhomerun.DeviceInfo
	tunerID string
}

func newFirmwareFixture(t *testing.T) *firmwareFixture {
	t.Helper()
	f := &firmwareFixture{store: newMemoryStore(), info: &hdhomerun.DeviceInfo{
		DeviceID: "ABCD1234", ModelNumber: "HDFX-4K", FirmwareVersion: "2", UpgradeAvailable: "3", TunerCount: 4,
	}}
	f.client = &fakeHDHRClient{
		discover: func(context.Context, string, string) (*hdhomerun.DeviceInfo, error) {
			info := *f.info
			return &info, nil
		},
		lineup: func(context.Context, string) ([]hdhomerun.LineupChannel, error) {
			return []hdhomerun.LineupChannel{{GuideNumber: "5.1", GuideName: "FIVE", URL: "http://192.0.2.1:5004/auto/v5.1"}}, nil
		},
	}
	f.service = NewServiceWithStore(f.store)
	f.service.hdhr = f.client
	f.service.firmwarePoll = time.Millisecond
	tuner, err := f.store.CreateTuner(context.Background(), &Tuner{
		Type: "hdhomerun", DeviceID: "ABCD1234", BaseURL: "http://192.0.2.1", DiscoverURL: "http://192.0.2.1/discover.json",
		Model: "OLD", Firmware: "1", TunerCount: 2, Status: "ok",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.tunerID = tuner.ID
	return f
}

func (f *firmwareFixture) tuner(t *testing.T) Tuner {
	t.Helper()
	tuner, err := f.store.GetTuner(context.Background(), f.tunerID)
	if err != nil || tuner == nil {
		t.Fatalf("GetTuner = %v, %v", tuner, err)
	}
	return *tuner
}

func (f *firmwareFixture) waitUntilIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, busy := f.service.updatingTuners.Load(f.tunerID); !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("firmware update never finished")
}

func TestScanTunerRefreshesDeviceDetails(t *testing.T) {
	f := newFirmwareFixture(t)
	if err := f.service.ScanTuner(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	got := f.tuner(t)
	if got.Firmware != "2" || got.FirmwareUpdate != "3" || got.Model != "HDFX-4K" || got.TunerCount != 4 {
		t.Fatalf("tuner = %+v, want the device's current details", got)
	}

	f.info.FirmwareVersion, f.info.UpgradeAvailable = "3", ""
	if err := f.service.ScanTuner(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	if got := f.tuner(t); got.Firmware != "3" || got.FirmwareUpdate != "" {
		t.Fatalf("tuner = %+v, want the notice cleared", got)
	}
}

func TestScanTunerKeepsDetailsItCannotTrust(t *testing.T) {
	for name, info := range map[string]hdhomerun.DeviceInfo{
		"another device": {DeviceID: "FFFF0000", FirmwareVersion: "9"},
		"no firmware":    {DeviceID: "ABCD1234"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFirmwareFixture(t)
			f.info = &info
			if err := f.service.ScanTuner(context.Background(), f.tunerID); err != nil {
				t.Fatalf("the lineup should still be scanned: %v", err)
			}
			if got := f.tuner(t); got.Firmware != "1" || got.Model != "OLD" {
				t.Fatalf("tuner = %+v, want stored details kept", got)
			}
		})
	}
}

func TestScanTunerKeepsChannelsWhenLineupIsEmpty(t *testing.T) {
	f := newFirmwareFixture(t)
	ctx := context.Background()
	if err := f.service.ScanTuner(ctx, f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.client.lineup = func(context.Context, string) ([]hdhomerun.LineupChannel, error) { return nil, nil }
	if err := f.service.ScanTuner(ctx, f.tunerID); err == nil {
		t.Fatal("an empty lineup should fail the scan")
	}
	channels, err := f.store.ListChannels(ctx, f.tunerID)
	if err != nil || len(channels) != 1 {
		t.Fatalf("channels = %d, %v, want the one from before", len(channels), err)
	}
	if got := f.tuner(t); got.Status != TunerStatusError || got.LastError == "" {
		t.Fatalf("tuner = %+v, want the failure recorded", got)
	}
}

func TestScanAllTunersCarriesOnPastFailures(t *testing.T) {
	f := newFirmwareFixture(t)
	if _, err := f.store.CreateTuner(context.Background(), &Tuner{Type: "hdhomerun", DeviceID: "BBBB0000", BaseURL: "http://192.0.2.2", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	working := f.client.lineup
	f.client.lineup = func(ctx context.Context, baseURL string) ([]hdhomerun.LineupChannel, error) {
		if baseURL == "http://192.0.2.2" {
			return nil, errors.New("offline")
		}
		return working(ctx, baseURL)
	}
	scanned, err := f.service.ScanAllTuners(context.Background())
	if scanned != 1 || err == nil {
		t.Fatalf("ScanAllTuners = %d, %v, want 1 and the other tuner's error", scanned, err)
	}
}

func TestInstallTunerFirmwareUpdatesAndRescans(t *testing.T) {
	f := newFirmwareFixture(t)
	ctx := context.Background()
	installed := make(chan struct{})
	back := make(chan struct{})
	f.client.install = func(context.Context, string) error { close(installed); return nil }
	f.client.discover = func(context.Context, string, string) (*hdhomerun.DeviceInfo, error) {
		select {
		case <-installed:
		default:
			info := *f.info
			return &info, nil
		}
		select {
		case <-back:
			return &hdhomerun.DeviceInfo{DeviceID: "ABCD1234", FirmwareVersion: "3"}, nil
		default:
			return nil, errors.New("restarting")
		}
	}
	if err := f.service.InstallTunerFirmware(ctx, f.tunerID); err != nil {
		t.Fatal(err)
	}
	if got := f.tuner(t); got.Status != TunerStatusUpdating {
		t.Fatalf("status = %q, want updating", got.Status)
	}
	if err := f.service.InstallTunerFirmware(ctx, f.tunerID); !errors.Is(err, ErrFirmwareUpdating) {
		t.Fatalf("second install = %v, want ErrFirmwareUpdating", err)
	}
	if err := f.service.ScanTuner(ctx, f.tunerID); !errors.Is(err, ErrFirmwareUpdating) {
		t.Fatalf("scan during update = %v, want ErrFirmwareUpdating", err)
	}
	close(back)
	f.waitUntilIdle(t)
	if got := f.tuner(t); got.Firmware != "3" || got.FirmwareUpdate != "" || got.Status != "ready" {
		t.Fatalf("tuner = %+v, want new firmware and status ready", got)
	}
}

func TestInstallTunerFirmwareReportsAnUpdateThatNeverLands(t *testing.T) {
	f := newFirmwareFixture(t)
	f.service.firmwareTimeout = 20 * time.Millisecond
	if err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if got := f.tuner(t); got.Status != TunerStatusError || got.LastError == "" {
		t.Fatalf("tuner = %+v, want the failure recorded", got)
	}
}

func TestInstallTunerFirmwareRefusals(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	addRecording := func(t *testing.T, f *firmwareFixture, status string, start time.Time) {
		t.Helper()
		if err := f.service.ScanTuner(ctx, f.tunerID); err != nil {
			t.Fatal(err)
		}
		channels, err := f.store.ListChannels(ctx, f.tunerID)
		if err != nil || len(channels) == 0 {
			t.Fatalf("channels = %v, %v", channels, err)
		}
		if _, err := f.store.CreateRecording(ctx, &Recording{ChannelID: channels[0].ID, Status: status, Start: start, Stop: start.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]struct {
		setup func(*testing.T, *firmwareFixture)
		want  error
	}{
		"up to date": {func(_ *testing.T, f *firmwareFixture) { f.info.UpgradeAvailable = "" }, ErrFirmwareUpToDate},
		"device busy": {func(_ *testing.T, f *firmwareFixture) {
			f.client.inUse = func(context.Context, string) (int, error) { return 1, nil }
		}, ErrTunerInUse},
		"device status unreadable": {func(_ *testing.T, f *firmwareFixture) {
			f.client.inUse = func(context.Context, string) (int, error) { return 0, errors.New("no status") }
		}, ErrTunerUnreachable},
		"device silent": {func(_ *testing.T, f *firmwareFixture) {
			f.client.discover = func(context.Context, string, string) (*hdhomerun.DeviceInfo, error) {
				return nil, errors.New("timeout")
			}
		}, ErrTunerUnreachable},
		"someone watching": {func(t *testing.T, f *firmwareFixture) {
			if err := f.service.ScanTuner(ctx, f.tunerID); err != nil {
				t.Fatal(err)
			}
			channels, _ := f.store.ListChannels(ctx, f.tunerID)
			if _, err := f.store.CreateSession(ctx, SessionCreate{TunerID: f.tunerID, ChannelID: channels[0].ID}); err != nil {
				t.Fatal(err)
			}
		}, ErrTunerInUse},
		"recording": {func(t *testing.T, f *firmwareFixture) {
			addRecording(t, f, "recording", now.Add(-time.Minute))
		}, ErrTunerInUse},
		"recording starts soon": {func(t *testing.T, f *firmwareFixture) {
			addRecording(t, f, "scheduled", now.Add(5*time.Minute))
		}, ErrTunerInUse},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFirmwareFixture(t)
			f.client.install = func(context.Context, string) error {
				t.Error("the device was told to install")
				return nil
			}
			tc.setup(t, f)
			if err := f.service.InstallTunerFirmware(ctx, f.tunerID); !errors.Is(err, tc.want) {
				t.Fatalf("InstallTunerFirmware = %v, want %v", err, tc.want)
			}
			if _, busy := f.service.updatingTuners.Load(f.tunerID); busy {
				t.Fatal("a refused update must not block the next one")
			}
		})
	}

	t.Run("a later recording does not block", func(t *testing.T) {
		f := newFirmwareFixture(t)
		f.service.firmwareTimeout = time.Millisecond
		addRecording(t, f, "scheduled", now.Add(3*time.Hour))
		if err := f.service.InstallTunerFirmware(ctx, f.tunerID); err != nil {
			t.Fatal(err)
		}
		f.waitUntilIdle(t)
	})
	t.Run("unknown tuner", func(t *testing.T) {
		f := newFirmwareFixture(t)
		if err := f.service.InstallTunerFirmware(ctx, "missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}
