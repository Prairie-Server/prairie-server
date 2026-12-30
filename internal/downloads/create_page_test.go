package downloads

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/models"
)

type createItemResolver struct{}

func (createItemResolver) GetByID(context.Context, string) (*models.MediaItem, error) {
	return &models.MediaItem{ContentID: "series", Type: "series"}, nil
}
