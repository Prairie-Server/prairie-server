package livetvlegacy

import "sync"

type tunerUpdateState int

const (
	tunerReserved tunerUpdateState = iota + 1
	tunerInstalling
)

// tunerGate keeps firmware updates apart from everything else that uses a
// tuner. Scans, playback starts and recording starts share a tuner; an update
// needs it alone, from the idle check until the device is back. The zero value
// is ready to use, and nothing here blocks.
type tunerGate struct {
	mu      sync.Mutex
	users   map[string]int
	updates map[string]tunerUpdateState
}

// enter registers a user of the tuner. It returns false while an update holds
// the tuner; otherwise the caller must call leave once.
func (g *tunerGate) enter(tunerID string) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.updates[tunerID] != 0 {
		return nil, false
	}
	if g.users == nil {
		g.users = map[string]int{}
	}
	g.users[tunerID]++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.users[tunerID]--; g.users[tunerID] <= 0 {
			delete(g.users, tunerID)
		}
	}, true
}

// reserve holds the tuner for an update until release.
func (g *tunerGate) reserve(tunerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.updates[tunerID] != 0 {
		return ErrFirmwareUpdating
	}
	if g.users[tunerID] > 0 {
		return ErrTunerInUse
	}
	if g.updates == nil {
		g.updates = map[string]tunerUpdateState{}
	}
	g.updates[tunerID] = tunerReserved
	return nil
}

// markInstalling records that the device accepted the update.
func (g *tunerGate) markInstalling(tunerID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.updates[tunerID] = tunerInstalling
}

func (g *tunerGate) installing(tunerID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.updates[tunerID] == tunerInstalling
}

func (g *tunerGate) release(tunerID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.updates, tunerID)
}
