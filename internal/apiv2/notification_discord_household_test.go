package apiv2

import (
	"github.com/prairie-server/prairie-server/internal/api/handlers"
	"github.com/prairie-server/prairie-server/internal/userstore"
)

func discordManagement(profiles []userstore.Profile) *handlers.DiscordNotificationsHandler {
	h := handlers.NewDiscordNotificationsHandler(nil, "")
	h.Stores = householdStores{profiles: profiles}
	return h
}
