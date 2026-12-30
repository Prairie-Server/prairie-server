package watchtogether

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/catalog"
)

type roomWatchDetail struct {
	versions []catalog.FileVersion
}

func (d roomWatchDetail) GetWatchDetail(context.Context, string, catalog.AccessFilter) (*catalog.WatchDetail, error) {
	return &catalog.WatchDetail{ContentID: "movie-1", Type: "movie", Versions: d.versions}, nil
}
