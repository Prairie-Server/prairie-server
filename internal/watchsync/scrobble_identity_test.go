package watchsync

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/userstore"
)

type fixedScrobbleIdentityResolver struct {
	identity userstore.WatchIdentity
}

func (r fixedScrobbleIdentityResolver) ResolveHistoryIdentity(context.Context, string) userstore.WatchIdentity {
	return r.identity
}
