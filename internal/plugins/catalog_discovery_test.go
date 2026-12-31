package plugins

import (
	"testing"

	pluginv1 "github.com/prairie-server/prairie-plugin-sdk/pkg/pluginproto/prairie/plugin/v1"
)

func TestCatalogEntriesForDiscoveryOffersRequestPluginsFromPrairieCatalog(t *testing.T) {
	for _, pluginID := range []string{"prairie.requests.arr", "prairie.requests.seerr"} {
		result := catalogEntriesForDiscovery([]CatalogEntry{{
			RepositoryID: 1,
			SourceKind:   RepositorySourcePrairie,
			Manifest:     &pluginv1.PluginManifest{PluginId: pluginID, Version: "1.0.0"},
		}})
		if len(result) != 1 {
			t.Errorf("%s: catalog entries = %d, want 1", pluginID, len(result))
		}
		if _, ok := officialPluginRepository(pluginID); !ok {
			t.Errorf("%s is not bound to a first-party repository", pluginID)
		}
	}
}

func TestCatalogEntriesForDiscoveryPreventsExternalSourceShadowing(t *testing.T) {
	result := catalogEntriesForDiscovery([]CatalogEntry{
		{
			RepositoryID: 9,
			SourceKind:   RepositorySourceExternal,
			Manifest:     &pluginv1.PluginManifest{PluginId: "prairie.tmdb", Version: "99.0.0"},
		},
		{
			RepositoryID: 1,
			SourceKind:   RepositorySourcePrairie,
			Manifest:     &pluginv1.PluginManifest{PluginId: "prairie.tmdb", Version: "1.0.0"},
		},
	})
	if len(result) != 1 {
		t.Fatalf("catalog entries = %d, want 1", len(result))
	}
	if result[0].RepositoryID != 1 {
		t.Fatalf("selected repository = %d, want official repository 1", result[0].RepositoryID)
	}
}
