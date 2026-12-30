package handlers

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/models"
)

type collectionGuardReader struct {
	items  []*models.MediaItem
	filter catalog.AccessFilter
	err    error
}

func (r *collectionGuardReader) GetByIDsWithAccess(_ context.Context, _ []string, filter catalog.AccessFilter) ([]*models.MediaItem, error) {
	r.filter = filter
	return r.items, r.err
}
