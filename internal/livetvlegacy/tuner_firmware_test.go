package livetvlegacy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/hdhomerun"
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

// idle reports whether no firmware update holds the tuner.
func (f *firmwareFixture) idle() bool {
	leave, ok := f.service.tuners.enter(f.tunerID)
	if ok {
		leave()
	}
	return ok
}

// listed is the tuner as clients see it.
func (f *firmwareFixture) listed(t *testing.T) Tuner {
	t.Helper()
	tuners, err := f.service.ListTuners(context.Background())
	if err != nil || len(tuners) != 1 {
		t.Fatalf("ListTuners = %v, %v", tuners, err)
	}
	return tuners[0]
}

func (f *firmwareFixture) waitUntilIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if f.idle() {
			return
		}
		time.Sleep(time.Millisecond) //nolint:forbidigo // the poll interval; the wait is on the tuner gate, which the update releases when it ends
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
	accepted, err := f.service.InstallTunerFirmware(ctx, f.tunerID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Status != TunerStatusUpdating || accepted.FirmwareUpdate != "3" {
		t.Fatalf("accepted = %+v, want the tuner shown as updating", accepted)
	}
	if got := f.tuner(t); got.Status == TunerStatusUpdating {
		t.Fatal("updating must not be stored, or a restarted server would show it forever")
	}
	if got := f.listed(t); got.Status != TunerStatusUpdating {
		t.Fatalf("status = %q, want updating", got.Status)
	}
	if _, err := f.service.InstallTunerFirmware(ctx, f.tunerID); !errors.Is(err, ErrFirmwareUpdating) {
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

func TestInstallTunerFirmwareSurvivesAClientDisconnect(t *testing.T) {
	f := newFirmwareFixture(t)
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	f.client.install = func(ctx context.Context, _ string) error {
		disconnect()
		return ctx.Err()
	}
	if _, err := f.service.InstallTunerFirmware(ctx, f.tunerID); err != nil {
		t.Fatalf("install = %v, want the update to carry on", err)
	}
	if got := f.listed(t); got.Status != TunerStatusUpdating {
		t.Fatalf("status = %q, want updating", got.Status)
	}
}

func TestInstallTunerFirmwareReportsAnUpdateThatNeverLands(t *testing.T) {
	f := newFirmwareFixture(t)
	f.service.firmwareTimeout = 20 * time.Millisecond
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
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
			if _, err := f.service.InstallTunerFirmware(ctx, f.tunerID); !errors.Is(err, tc.want) {
				t.Fatalf("InstallTunerFirmware = %v, want %v", err, tc.want)
			}
			if !f.idle() {
				t.Fatal("a refused update must not block the next one")
			}
		})
	}

	t.Run("a later recording does not block", func(t *testing.T) {
		f := newFirmwareFixture(t)
		f.service.firmwareTimeout = time.Millisecond
		addRecording(t, f, "scheduled", now.Add(3*time.Hour))
		if _, err := f.service.InstallTunerFirmware(ctx, f.tunerID); err != nil {
			t.Fatal(err)
		}
		f.waitUntilIdle(t)
	})
	t.Run("unknown tuner", func(t *testing.T) {
		f := newFirmwareFixture(t)
		if _, err := f.service.InstallTunerFirmware(ctx, "missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

// failingStore fails the call a test names. The hook gets the store method and
// how many times it has been called, counting from 1.
type failingStore struct {
	*memoryStore
	mu    sync.Mutex
	calls map[string]int
	fail  func(method string, call int) error
}

func (s *failingStore) check(method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[method]++
	return s.fail(method, s.calls[method])
}

func (s *failingStore) GetTuner(ctx context.Context, id string) (*Tuner, error) {
	if err := s.check("GetTuner"); err != nil {
		return nil, err
	}
	return s.memoryStore.GetTuner(ctx, id)
}

func (s *failingStore) ListTuners(ctx context.Context) ([]Tuner, error) {
	if err := s.check("ListTuners"); err != nil {
		return nil, err
	}
	return s.memoryStore.ListTuners(ctx)
}

func (s *failingStore) UpdateTuner(ctx context.Context, tuner *Tuner) error {
	if err := s.check("UpdateTuner"); err != nil {
		return err
	}
	return s.memoryStore.UpdateTuner(ctx, tuner)
}

func (s *failingStore) ReleaseSessionsLastSeenBefore(ctx context.Context, cutoff time.Time) ([]LiveSession, error) {
	if err := s.check("ReleaseSessionsLastSeenBefore"); err != nil {
		return nil, err
	}
	return s.memoryStore.ReleaseSessionsLastSeenBefore(ctx, cutoff)
}

func (s *failingStore) ActiveSessionTunerIndices(ctx context.Context, tunerID string) ([]int, error) {
	if err := s.check("ActiveSessionTunerIndices"); err != nil {
		return nil, err
	}
	return s.memoryStore.ActiveSessionTunerIndices(ctx, tunerID)
}

func (s *failingStore) ListChannels(ctx context.Context, tunerID string) ([]Channel, error) {
	if err := s.check("ListChannels"); err != nil {
		return nil, err
	}
	return s.memoryStore.ListChannels(ctx, tunerID)
}

func (s *failingStore) ListRecordings(ctx context.Context, status string) ([]Recording, error) {
	if err := s.check("ListRecordings"); err != nil {
		return nil, err
	}
	return s.memoryStore.ListRecordings(ctx, status)
}

func (f *firmwareFixture) failStore(fail func(method string, call int) error) {
	f.service.store = &failingStore{memoryStore: f.store, calls: map[string]int{}, fail: fail}
}

// An update must not start when Prairie can't tell whether the tuner is idle.
func TestInstallTunerFirmwareStopsOnStoreErrors(t *testing.T) {
	errStore := errors.New("database down")
	for _, method := range []string{
		"GetTuner", "UpdateTuner", "ReleaseSessionsLastSeenBefore",
		"ActiveSessionTunerIndices", "ListChannels", "ListRecordings",
	} {
		t.Run(method, func(t *testing.T) {
			f := newFirmwareFixture(t)
			f.client.install = func(context.Context, string) error {
				t.Error("the device was told to install")
				return nil
			}
			f.failStore(func(called string, _ int) error {
				if called == method {
					return errStore
				}
				return nil
			})
			if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); !errors.Is(err, errStore) {
				t.Fatalf("InstallTunerFirmware = %v, want the store error", err)
			}
			if !f.idle() {
				t.Fatal("a failed start must not block the next update")
			}
		})
	}
}

func TestInstallTunerFirmwareReportsADeviceThatRefuses(t *testing.T) {
	f := newFirmwareFixture(t)
	f.client.install = func(context.Context, string) error { return errors.New("refused") }
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); !errors.Is(err, ErrTunerUnreachable) {
		t.Fatalf("InstallTunerFirmware = %v, want ErrTunerUnreachable", err)
	}
	if !f.idle() {
		t.Fatal("a refused update must not block the next one")
	}
}

// Once the device has accepted the update, passing store and lineup errors must
// not stop Prairie from confirming it.
func TestInstallTunerFirmwareRidesOutPassingErrors(t *testing.T) {
	f := newFirmwareFixture(t)
	f.client.install = func(context.Context, string) error {
		f.info.FirmwareVersion, f.info.UpgradeAvailable = "3", ""
		return nil
	}
	working := f.client.lineup
	scans := 0
	f.client.lineup = func(ctx context.Context, baseURL string) ([]hdhomerun.LineupChannel, error) {
		if scans++; scans == 1 {
			return nil, errors.New("still starting")
		}
		return working(ctx, baseURL)
	}
	f.failStore(func(method string, call int) error {
		// The second calls are the first poll and saving the new firmware.
		if call == 2 && (method == "UpdateTuner" || method == "GetTuner") {
			return errors.New("database blip")
		}
		return nil
	})
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if got := f.tuner(t); got.Firmware != "3" || got.Status != "ready" || scans != 2 {
		t.Fatalf("tuner = %+v after %d scans, want new firmware and status ready", got, scans)
	}
}

func TestFirmwareUpdateStopsWhenTheTunerIsRemoved(t *testing.T) {
	f := newFirmwareFixture(t)
	f.client.install = func(ctx context.Context, _ string) error { return f.store.DeleteTuner(ctx, f.tunerID) }
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if tuner, err := f.store.GetTuner(context.Background(), f.tunerID); err != nil || tuner != nil {
		t.Fatalf("GetTuner = %v, %v, want the tuner to stay removed", tuner, err)
	}
}

func TestScanAllTunersReportsAStoreError(t *testing.T) {
	f := newFirmwareFixture(t)
	errStore := errors.New("database down")
	f.failStore(func(string, int) error { return errStore })
	if scanned, err := f.service.ScanAllTuners(context.Background()); scanned != 0 || !errors.Is(err, errStore) {
		t.Fatalf("ScanAllTuners = %d, %v, want the store error", scanned, err)
	}
}

func TestFirmwareNeedsAStoreAndASafeAddress(t *testing.T) {
	if _, err := NewServiceWithStore(nil).InstallTunerFirmware(context.Background(), "any"); err == nil {
		t.Fatal("installing without a store should fail")
	}
	f := newFirmwareFixture(t)
	tuner := f.tuner(t)
	tuner.BaseURL, tuner.DiscoverURL = "file:///etc/passwd", ""
	if _, err := f.store.CreateTuner(context.Background(), &tuner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err == nil {
		t.Fatal("installing at a non-HTTP address should fail")
	}
	if _, err := f.service.discoverTuner(context.Background(), &tuner); err == nil {
		t.Fatal("discovering at a non-HTTP address should fail")
	}
}

// Playback and recordings that started after the idle check would be cut off by
// the restart.
func TestFirmwareUpdateHoldsTheTuner(t *testing.T) {
	f := newFirmwareFixture(t)
	ctx := context.Background()
	if err := f.service.ScanTuner(ctx, f.tunerID); err != nil {
		t.Fatal(err)
	}
	channels, err := f.store.ListChannels(ctx, f.tunerID)
	if err != nil || len(channels) != 1 {
		t.Fatalf("channels = %v, %v", channels, err)
	}
	now := time.Now()
	recording, err := f.store.CreateRecording(ctx, &Recording{ChannelID: channels[0].ID, Status: "scheduled", Start: now.Add(-time.Minute), Stop: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.tuners.reserve(f.tunerID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.StartChannelSession(ctx, channels[0].ID, 1, "p", ClientCapabilities{}); !errors.Is(err, ErrFirmwareUpdating) {
		t.Fatalf("StartChannelSession = %v, want ErrFirmwareUpdating", err)
	}
	recorder := NewRecorder(f.service, t.TempDir(), "ffmpeg")
	started, _, failed, err := recorder.Process(ctx)
	if err != nil || started != 0 || failed != 0 {
		t.Fatalf("Process = %d started, %d failed, %v, want the recording left alone", started, failed, err)
	}
	if got, err := f.store.GetRecording(ctx, recording.ID); err != nil || got.Status != "scheduled" {
		t.Fatalf("recording = %+v, %v, want it still scheduled", got, err)
	}
	f.service.tuners.release(f.tunerID)
	if _, err := f.service.StartChannelSession(ctx, channels[0].ID, 1, "p", ClientCapabilities{}); err != nil {
		t.Fatalf("StartChannelSession after the update = %v", err)
	}
}

func TestInstallTunerFirmwareWaitsForARunningScan(t *testing.T) {
	f := newFirmwareFixture(t)
	working := f.client.lineup
	f.client.lineup = func(ctx context.Context, baseURL string) ([]hdhomerun.LineupChannel, error) {
		if _, err := f.service.InstallTunerFirmware(ctx, f.tunerID); !errors.Is(err, ErrTunerInUse) {
			t.Errorf("install during a scan = %v, want ErrTunerInUse", err)
		}
		return working(ctx, baseURL)
	}
	if err := f.service.ScanTuner(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	if !f.idle() {
		t.Fatal("the refused update still holds the tuner")
	}
}

func TestScanTunerReportsDetailsItCannotSave(t *testing.T) {
	f := newFirmwareFixture(t)
	errStore := errors.New("database down")
	f.failStore(func(method string, _ int) error {
		if method == "UpdateTuner" {
			return errStore
		}
		return nil
	})
	if err := f.service.ScanTuner(context.Background(), f.tunerID); !errors.Is(err, errStore) {
		t.Fatalf("ScanTuner = %v, want the store error", err)
	}
}

// The firmware that confirmed the update is the one stored, even if the device
// goes quiet again right after.
func TestFirmwareUpdateStoresTheConfirmedVersion(t *testing.T) {
	f := newFirmwareFixture(t)
	asked := 0
	f.client.discover = func(context.Context, string, string) (*hdhomerun.DeviceInfo, error) {
		switch asked++; asked {
		case 1:
			info := *f.info
			return &info, nil
		case 2:
			return &hdhomerun.DeviceInfo{DeviceID: "ABCD1234", FirmwareVersion: "3"}, nil
		default:
			return nil, errors.New("offline")
		}
	}
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if got := f.tuner(t); got.Firmware != "3" || got.Status != "ready" {
		t.Fatalf("tuner = %+v, want the confirmed firmware", got)
	}
}

func TestFirmwareFailureIsSavedOnceTheStoreAnswers(t *testing.T) {
	f := newFirmwareFixture(t)
	f.service.firmwareTimeout = time.Nanosecond
	f.failStore(func(method string, call int) error {
		// The first save is the device details, before the update starts.
		if method == "UpdateTuner" && (call == 2 || call == 3) {
			return errors.New("database blip")
		}
		return nil
	})
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if got := f.tuner(t); got.Status != TunerStatusError || got.LastError == "" {
		t.Fatalf("tuner = %+v, want the failure recorded", got)
	}
}

func TestFirmwareUpdateLetsGoWhenTheStoreStaysDown(t *testing.T) {
	f := newFirmwareFixture(t)
	f.service.firmwareTimeout = time.Nanosecond
	f.service.firmwareSaveTimeout = 10 * time.Millisecond
	f.failStore(func(method string, call int) error {
		if method == "GetTuner" && call > 1 {
			return errors.New("database down")
		}
		return nil
	})
	if _, err := f.service.InstallTunerFirmware(context.Background(), f.tunerID); err != nil {
		t.Fatal(err)
	}
	f.waitUntilIdle(t)
	if got := f.listed(t); got.Status == TunerStatusUpdating {
		t.Fatal("clients would wait for the update forever")
	}
}
