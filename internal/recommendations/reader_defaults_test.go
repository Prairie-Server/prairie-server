package recommendations

import (
	"github.com/prairie-server/prairie-server/internal/userstore"
)

// watchedStore is a user store in which profile p1 watched the given items.
func watchedStore(ids ...string) fakeSignalProvider {
	store := &fakeSignalStore{}
	for _, id := range ids {
		store.progress = append(store.progress, userstore.WatchProgress{ProfileID: "p1", MediaItemID: id, Completed: true})
	}
	return fakeSignalProvider{store: store}
}
