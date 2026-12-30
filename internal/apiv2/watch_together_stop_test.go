package apiv2

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/watchtogether"
)

type fakeRoomStop struct {
}

func (f *fakeRoomStop) StopWatchTogetherPlayback(_ context.Context, room string, user int, profile string) (watchtogether.Snapshot, string, error) {
	panic("unused")
}
