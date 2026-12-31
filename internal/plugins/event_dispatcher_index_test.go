package plugins

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	pluginv1 "github.com/prairie-server/prairie-plugin-sdk/pkg/pluginproto/prairie/plugin/v1"

	"github.com/prairie-server/prairie-server/internal/cache"
	"github.com/prairie-server/prairie-server/internal/events"
	"github.com/prairie-server/prairie-server/internal/pluginhost"
)

// countingDispatchStore is a taskInstallationStore that counts every read the
// dispatcher makes, so tests can assert store reads per event.
type countingDispatchStore struct {
	mu               sync.Mutex
	installations    []*Installation
	capabilities     map[int][]*Capability
	listEnabled      int
	listCapabilities int
	// onListEnabled, when set, runs inside ListEnabled so a test can land an
	// invalidation while a rebuild is in flight.
	onListEnabled func()
	// capabilitiesErr fails a ListCapabilitiesFor that asks for the listed installations.
	capabilitiesErr map[int]error
}

func (s *countingDispatchStore) ListEnabled(context.Context) ([]*Installation, error) {
	s.mu.Lock()
	s.listEnabled++
	hook := s.onListEnabled
	out := append([]*Installation(nil), s.installations...)
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return out, nil
}

func (s *countingDispatchStore) ListCapabilities(ctx context.Context, id int) ([]*Capability, error) {
	capabilities, err := s.ListCapabilitiesFor(ctx, []int{id})
	return capabilities[id], err
}

func (s *countingDispatchStore) ListCapabilitiesFor(_ context.Context, ids []int) (map[int][]*Capability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listCapabilities++
	byInstallation := make(map[int][]*Capability, len(ids))
	for _, id := range ids {
		if err := s.capabilitiesErr[id]; err != nil {
			return nil, err
		}
		byInstallation[id] = s.capabilities[id]
	}
	return byInstallation, nil
}

func (s *countingDispatchStore) reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listEnabled + s.listCapabilities
}

func (s *countingDispatchStore) resetReads() {
	s.mu.Lock()
	s.listEnabled, s.listCapabilities = 0, 0
	s.mu.Unlock()
}

// install adds an enabled installation, as another replica's admin action
// would by writing plugin_installations and plugin_capabilities.
func (s *countingDispatchStore) install(installation *Installation, capabilities ...*Capability) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installations = append(s.installations, installation)
	if s.capabilities == nil {
		s.capabilities = make(map[int][]*Capability)
	}
	s.capabilities[installation.ID] = capabilities
}

// disable drops an installation from the enabled set.
func (s *countingDispatchStore) disable(installationID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.installations[:0:0]
	for _, installation := range s.installations {
		if installation.ID != installationID {
			kept = append(kept, installation)
		}
	}
	s.installations = kept
}

// delivery is one HandleEvent call the dispatcher made.
type delivery struct {
	installationID int
	capabilityID   string
	eventName      string
}

// deliveryRecorder resolves every installation to a client that records the
// call. dispatchEnvelope waits for its deliveries, so
// they have finished recording by the time they return.
type deliveryRecorder struct {
	mu   sync.Mutex
	seen []delivery
}

func (r *deliveryRecorder) EventConsumerClient(_ context.Context, installationID int, capabilityID string) (eventConsumerClient, error) {
	return recordingConsumer{recorder: r, installationID: installationID, capabilityID: capabilityID}, nil
}

func (r *deliveryRecorder) take() []delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.seen
	r.seen = nil
	return out
}

type recordingConsumer struct {
	recorder       *deliveryRecorder
	installationID int
	capabilityID   string
}

func (c recordingConsumer) HandleEvent(_ context.Context, req *pluginv1.HandleEventRequest) (*pluginv1.HandleEventResponse, error) {
	c.recorder.mu.Lock()
	c.recorder.seen = append(c.recorder.seen, delivery{
		installationID: c.installationID,
		capabilityID:   c.capabilityID,
		eventName:      req.GetEventName(),
	})
	c.recorder.mu.Unlock()
	return &pluginv1.HandleEventResponse{}, nil
}

func eventConsumer(installationID int, id string, subscriptions ...string) *Capability {
	values := make([]any, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		values = append(values, subscription)
	}
	return &Capability{
		InstallationID: installationID,
		Type:           "event_consumer.v1",
		ID:             id,
		Metadata:       map[string]any{"subscriptions": values},
	}
}

// newIndexFixture returns a store with one builtin and three plugin
// installations, of which only installation 1 subscribes to
// catalog.library.changed and installation 3 subscribes to a plugin event.
func newIndexFixture() *countingDispatchStore {
	store := &countingDispatchStore{}
	store.install(&Installation{ID: 1, PluginID: "silo.alpha", Enabled: true},
		eventConsumer(1, "first", "catalog.library.changed"),
		eventConsumer(1, "second", "catalog.library.changed", "scan.completed"),
	)
	store.install(&Installation{ID: 2, PluginID: "silo.metadata", Enabled: true},
		&Capability{InstallationID: 2, Type: "metadata_provider.v1", ID: "tmdb"},
	)
	store.install(&Installation{ID: 3, PluginID: "silo.gamma", Enabled: true},
		eventConsumer(3, "watcher", "plugin.silo.alpha.submitted"),
	)
	store.install(&Installation{ID: 4, PluginID: "silo.builtin", Kind: KindBuiltin, Enabled: true})
	return store
}

func mediaAdded() events.Envelope {
	return catalogEnvelope("catalog.library.changed", `{"library_id":1,"reason":"scan","new":2}`)
}

// TestDispatcherFollowsPluginsChangedFromAnotherReplica simulates an admin
// enabling, then disabling, a plugin on another API replica: that replica
// writes the database and publishes cache.EventPluginsChanged, which reaches
// this replica's dispatcher over the event bus. Each notification drops the
// index, the next event rebuilds it (1+N store reads), and the events after
// it cost none.
func TestDispatcherFollowsPluginsChangedFromAnotherReplica(t *testing.T) {
	ctx := t.Context()
	bus := newFakeBus()
	store := newIndexFixture()
	recorder := &deliveryRecorder{}
	d := NewEventDispatcher(bus, nil, store, recorder, newMemoryDeliveryStore(), 4)
	if err := d.Start(ctx); err != nil {
		t.Fatalf("start dispatcher: %v", err)
	}
	t.Cleanup(d.Stop)

	publish := func() []int {
		t.Helper()
		d.dispatchEnvelope(ctx, mediaAdded())
		var ids []int
		for _, delivered := range recorder.take() {
			ids = append(ids, delivered.installationID)
		}
		return ids
	}
	pluginsChanged := func(payload string) {
		t.Helper()
		if err := bus.Publish(ctx, cache.ChannelAdmin, cache.Event{Type: cache.EventPluginsChanged, Payload: payload}); err != nil {
			t.Fatalf("publish plugins_changed: %v", err)
		}
	}
	wantReads := func(step string, want int) {
		t.Helper()
		got := store.reads()
		t.Logf("%s: %d store reads", step, got)
		if got != want {
			t.Fatalf("%s: store reads = %d, want %d", step, got, want)
		}
		store.resetReads()
	}

	if got := publish(); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("initial deliveries = %v, want [1]", got)
	}
	store.resetReads()

	// The other replica commits the new installation. Until its notification
	// arrives this replica keeps dispatching from its index.
	store.install(&Installation{ID: 5, PluginID: "silo.delta", Enabled: true},
		eventConsumer(5, "watcher", "catalog.library.changed"),
	)
	if got := publish(); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("deliveries before plugins_changed = %v, want [1]", got)
	}
	wantReads("event before plugins_changed", 0)

	pluginsChanged("")
	wantReads("plugins_changed after enable elsewhere", 0)
	if got := sortedInts(publish()); !reflect.DeepEqual(got, []int{1, 5}) {
		t.Fatalf("deliveries after enable elsewhere = %v, want [1 5]", got)
	}
	// ListEnabled plus one ListCapabilitiesFor, however many are enabled.
	wantReads("first event after enable elsewhere", 2)
	publish()
	wantReads("next event after enable elsewhere", 0)

	store.disable(1)
	pluginsChanged(`{"installation_id":1}`)
	wantReads("plugins_changed after disable elsewhere", 0)
	if got := publish(); !reflect.DeepEqual(got, []int{5}) {
		t.Fatalf("deliveries after disable elsewhere = %v, want [5]", got)
	}
	// ListEnabled plus one ListCapabilitiesFor, however many are enabled.
	wantReads("first event after disable elsewhere", 2)
	publish()
	wantReads("next event after disable elsewhere", 0)
}

func TestIndexLeavesOutOnlyAnUnreadableInstallation(t *testing.T) {
	store := newIndexFixture()
	store.install(&Installation{ID: 90, PluginID: "test.good", Enabled: true},
		eventConsumer(90, "watcher", "catalog.library.changed"))
	store.install(&Installation{ID: 91, PluginID: "test.bad", Enabled: true},
		eventConsumer(91, "watcher", "catalog.library.changed"))
	store.capabilitiesErr = map[int]error{91: errors.New("bad metadata")}
	dispatcher := &EventDispatcher{installations: store, now: time.Now, indexMaxAge: time.Hour}

	subscribed := func() []int {
		t.Helper()
		subscribers, err := dispatcher.subscribers(context.Background(), "catalog.library.changed")
		if err != nil {
			t.Fatalf("subscribers: %v", err)
		}
		var ids []int
		for _, subscriber := range subscribers {
			ids = append(ids, subscriber.installationID)
		}
		return ids
	}
	if got := subscribed(); !slices.Contains(got, 90) || slices.Contains(got, 91) {
		t.Fatalf("subscribers with 91 unreadable = %v, want 90 without 91", got)
	}
	// The incomplete index was not kept, so the next event sees the repair.
	store.capabilitiesErr = nil
	if got := subscribed(); !slices.Contains(got, 90) || !slices.Contains(got, 91) {
		t.Fatalf("subscribers after repair = %v, want 90 and 91", got)
	}
}

// dispatchingPublisher hands each published envelope straight to a dispatcher
// and waits for its deliveries.
type dispatchingPublisher struct{ dispatcher *EventDispatcher }

func (p dispatchingPublisher) Publish(ctx context.Context, env events.Envelope) error {
	p.dispatcher.dispatchEnvelope(ctx, env)
	return nil
}

// newTargetFixture returns a RuntimeHost bound to prairie.sender and the
// deliveries its events cause. Installations 1 and 2 subscribe and share a
// plugin ID, so filtering by plugin cannot tell them apart; 3 subscribes as
// another plugin and 4 doesn't subscribe.
func newTargetFixture() (*pluginhost.RuntimeHostServer, *deliveryRecorder) {
	const event = "plugin.prairie.sender.greet"
	store := &countingDispatchStore{}
	store.install(&Installation{ID: 1, PluginID: "prairie.peer", Enabled: true}, eventConsumer(1, "events", event))
	store.install(&Installation{ID: 2, PluginID: "prairie.peer", Enabled: true}, eventConsumer(2, "events", event))
	store.install(&Installation{ID: 3, PluginID: "prairie.other", Enabled: true}, eventConsumer(3, "events", event))
	store.install(&Installation{ID: 4, PluginID: "prairie.deaf", Enabled: true}, eventConsumer(4, "events", "scan.completed"))
	recorder := &deliveryRecorder{}
	d := NewEventDispatcher(newFakeBus(), nil, store, recorder, newMemoryDeliveryStore(), 4)
	return pluginhost.NewRuntimeHostServer(dispatchingPublisher{d}, nil, "prairie.sender"), recorder
}

func TestPublishEventToInstallationReachesOnlyItsTarget(t *testing.T) {
	host, recorder := newTargetFixture()
	for _, tc := range []struct {
		name   string
		target int64
		want   []delivery
	}{
		{"subscriber", 2, []delivery{{installationID: 2, capabilityID: "events", eventName: "plugin.prairie.sender.greet"}}},
		{"not subscribed", 4, nil},
	} {
		if _, err := host.PublishEventToInstallation(context.Background(), &pluginv1.PublishEventToInstallationRequest{
			TargetInstallationId: tc.target,
			EventName:            "greet",
		}); err != nil {
			t.Fatalf("%s: PublishEventToInstallation: %v", tc.name, err)
		}
		if got := recorder.take(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: deliveries = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func sortedInts(values []int) []int {
	out := slices.Clone(values)
	slices.Sort(out)
	return out
}
