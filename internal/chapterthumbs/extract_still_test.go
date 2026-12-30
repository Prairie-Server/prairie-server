package chapterthumbs

import (
	"context"

	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/nodesource"
)

type fakeFileGranter struct{}

func (fakeFileGranter) ForFile(context.Context, int, *models.MediaFile) (string, error) {
	return "grant-token", nil
}

var _ nodesource.FileGranter = fakeFileGranter{}
