package apiv2

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/watchtogether"
)

type fakeRoomSelectionMode struct {
}

func (f *fakeRoomSelectionMode) UpdateWatchTogetherSelectionMode(_ context.Context, room string, user int, profile string, mode watchtogether.RoomSelectionMode) (watchtogether.Snapshot, string, error) {
	panic("unused")
}
