package jellycompat

import (
	"github.com/prairie-server/prairie-server/internal/models"
)

func ep(id string) *models.Episode {
	return &models.Episode{ContentID: id}
}
