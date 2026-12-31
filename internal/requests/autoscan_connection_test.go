package requests

import (
	"context"
	"errors"
	"testing"
)

const testAutoscanConnectionID = "autoscan-1"

// savingStore records the row a create or update hands to the repository.
type savingStore struct {
	*fakeStore
	saved *Integration
}

func (s *savingStore) SaveIntegrationWithDefaults(_ context.Context, in Integration, _ bool) (*Integration, error) {
	s.saved = &in
	return &in, nil
}

type fakeAutoscanConnections struct {
	connections map[string]AutoscanConnection
	calls       int
}

func (f *fakeAutoscanConnections) AutoscanConnection(_ context.Context, id string) (AutoscanConnection, error) {
	f.calls++
	conn, ok := f.connections[id]
	if !ok {
		return AutoscanConnection{}, ErrNotFound
	}
	return conn, nil
}

// newAutoscanReuseService has a saved request server "router-1" and one
// reusable autoscan connection.
func newAutoscanReuseService() (*Service, *savingStore, *fakeRouterProvider, *fakeAutoscanConnections) {
	fake := newFakeStore()
	fake.integrations = []Integration{routerInst("router-1")}
	service, router := newRoutedService(fake)
	store := &savingStore{fakeStore: fake}
	service.store = store
	lookup := &fakeAutoscanConnections{connections: map[string]AutoscanConnection{
		testAutoscanConnectionID: {BaseURL: "http://radarr.test:7878", APIKey: "autoscan-key"},
	}}
	service.SetAutoscanConnectionLookup(lookup)
	return service, store, router, lookup
}

// reusingInst names an autoscan connection while also sending an address and
// key of its own, which must never be paired with the connection's.
func reusingInst(connectionID string) Integration {
	in := routerInst("router-1")
	in.BaseURL = "http://attacker.example"
	in.APIKeyRef = "sent-key"
	in.AutoscanConnectionID = connectionID
	return in
}

func TestSaveTakesAddressAndKeyFromAutoscanConnection(t *testing.T) {
	admin := Viewer{UserID: 1, IsAdmin: true}
	for name, save := range map[string]func(*Service, Integration) error{
		"create": func(s *Service, in Integration) error {
			_, err := s.CreateIntegration(t.Context(), admin, in)
			return err
		},
		"update": func(s *Service, in Integration) error {
			_, err := s.UpdateIntegration(t.Context(), admin, in)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, store, router, _ := newAutoscanReuseService()
			if err := save(service, reusingInst(testAutoscanConnectionID)); err != nil {
				t.Fatalf("save: %v", err)
			}
			if store.saved == nil {
				t.Fatal("nothing was saved")
			}
			if store.saved.BaseURL != "http://radarr.test:7878" || store.saved.APIKeyRef != "autoscan-key" {
				t.Fatalf("saved %q with key %q, want the connection's own", store.saved.BaseURL, store.saved.APIKeyRef)
			}
			if router.validateCalls != 1 {
				t.Fatalf("plugin Validate calls = %d, want 1", router.validateCalls)
			}
		})
	}
}

func TestLoadIntegrationOptionsProbesAutoscanConnection(t *testing.T) {
	service, _, router, _ := newAutoscanReuseService()
	in := reusingInst(testAutoscanConnectionID)
	in.ID = ""
	if _, err := service.LoadIntegrationOptions(t.Context(), Viewer{UserID: 1, IsAdmin: true}, in); err != nil {
		t.Fatalf("LoadIntegrationOptions: %v", err)
	}
	if router.gotOptionsConn.BaseURL != "http://radarr.test:7878" || router.gotOptionsConn.APIKey != "autoscan-key" {
		t.Fatalf("probed %q with key %q, want the connection's own", router.gotOptionsConn.BaseURL, router.gotOptionsConn.APIKey)
	}
}

func TestAutoscanConnectionRefusals(t *testing.T) {
	admin := Viewer{UserID: 1, IsAdmin: true}
	for name, tc := range map[string]struct {
		id          string
		unsupported bool
		want        string
	}{
		"missing":     {id: "gone", want: autoscanConnectionMissing},
		"linked":      {id: "linked", want: autoscanConnectionLinked},
		"no key":      {id: "no-key", want: autoscanConnectionIncomplete},
		"no address":  {id: "no-address", want: autoscanConnectionIncomplete},
		"unsupported": {id: testAutoscanConnectionID, unsupported: true, want: autoscanConnectionUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			service, store, router, lookup := newAutoscanReuseService()
			lookup.connections["linked"] = AutoscanConnection{Linked: true}
			lookup.connections["no-key"] = AutoscanConnection{BaseURL: "http://radarr.test:7878"}
			lookup.connections["no-address"] = AutoscanConnection{APIKey: "autoscan-key"}
			if tc.unsupported {
				service.SetAutoscanConnectionLookup(nil)
			}
			_, createErr := service.CreateIntegration(t.Context(), admin, reusingInst(tc.id))
			_, optionsErr := service.LoadIntegrationOptions(t.Context(), admin, reusingInst(tc.id))
			for call, err := range map[string]error{"create": createErr, "options": optionsErr} {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("%s: err = %v, want *ValidationError", call, err)
				}
				if got := ve.FieldErrors[fieldAutoscanConnection]; got != tc.want {
					t.Errorf("%s: field error = %q, want %q", call, got, tc.want)
				}
			}
			if store.saved != nil || router.validateCalls != 0 || router.gotOptionsConn.BaseURL != "" {
				t.Fatal("a refused connection reached the plugin or the store")
			}
		})
	}
}

func TestAutoscanConnectionNeedsAdmin(t *testing.T) {
	service, _, _, lookup := newAutoscanReuseService()
	member := Viewer{UserID: 2}
	_, createErr := service.CreateIntegration(t.Context(), member, reusingInst(testAutoscanConnectionID))
	_, updateErr := service.UpdateIntegration(t.Context(), member, reusingInst(testAutoscanConnectionID))
	_, optionsErr := service.LoadIntegrationOptions(t.Context(), member, reusingInst(testAutoscanConnectionID))
	for call, err := range map[string]error{"create": createErr, "update": updateErr, "options": optionsErr} {
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: err = %v, want ErrForbidden", call, err)
		}
	}
	if lookup.calls != 0 {
		t.Fatalf("connection lookups = %d, want 0", lookup.calls)
	}
}
