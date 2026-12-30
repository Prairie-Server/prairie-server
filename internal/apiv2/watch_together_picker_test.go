package apiv2

import (
	"context"

	catalogpkg "github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/watchtogether"
)

type fakePicker struct {
}

func (f *fakePicker) CheckSuggestionRoomProof(room string, user int, profile, token string) error {
	panic("unused")
}

func (f *fakePicker) RoomPicker(_ context.Context, room string, user int, profile string, filter catalogpkg.AccessFilter) (watchtogether.PickerView, error) {
	panic("unused")
}
