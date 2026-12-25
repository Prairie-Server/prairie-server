package hdhomerun

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverReadsUpgradeAvailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"DeviceID":"ABCD1234","FirmwareVersion":"20261223","UpgradeAvailable":"20261224"}`))
	}))
	defer srv.Close()
	info, err := NewClient(srv.Client()).Discover(context.Background(), srv.URL+"/discover.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if info.UpgradeAvailable != "20261224" {
		t.Fatalf("UpgradeAvailable = %q", info.UpgradeAvailable)
	}
}

func TestInstallFirmwarePostsToTheDevice(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/system.post" || r.URL.Query().Get("upgrade") != "install" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	if err := client.InstallFirmware(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	status = http.StatusForbidden
	if err := client.InstallFirmware(context.Background(), srv.URL); err == nil {
		t.Fatal("a refusal should be an error")
	}
	if err := client.InstallFirmware(context.Background(), ""); err == nil {
		t.Fatal("a blank base url should be an error")
	}
}

func TestTunersInUse(t *testing.T) {
	for body, want := range map[string]int{
		`[{"Resource":"tuner0"},{"Resource":"tuner1"}]`:                                          0,
		`[{"Resource":"tuner0","VctNumber":"5.1","TargetIP":"192.0.2.9"},{"Resource":"tuner1"}]`: 1,
		`null`: -1,
		`nope`: -1,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		got, err := NewClient(srv.Client()).TunersInUse(context.Background(), srv.URL)
		srv.Close()
		if want < 0 {
			if err == nil {
				t.Errorf("%s: want an error", body)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%s: got %d, %v, want %d", body, got, err, want)
		}
	}
}
