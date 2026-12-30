package plugins

import (
	"testing"

	pluginv1 "github.com/prairie-server/prairie-plugin-sdk/pkg/pluginproto/prairie/plugin/v1"
)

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
