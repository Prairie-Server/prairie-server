package catalog

import (
	"context"
	"testing"

	"github.com/prairie-server/prairie-server/internal/imagesize"
	"github.com/prairie-server/prairie-server/internal/models"
)

const testPhotoPath = "tmdb/people/287/profile/original.abc123.webp"

func personCreditPhoto(t *testing.T, size imagesize.Size) (*recordingCatalogImageResolver, PersonCredit) {
	t.Helper()
	resolver := &recordingCatalogImageResolver{}
	detail := &DetailService{}
	detail.SetImageResolver(resolver)

	credits := detail.personCredits(
		context.Background(),
		[]models.ItemPerson{{Person: models.Person{ID: 287, Name: "Brad Pitt", PhotoPath: testPhotoPath}}},
		AccessFilter{ImageSize: size},
	)
	if len(credits) != 1 {
		t.Fatalf("credits = %d, want 1", len(credits))
	}
	return resolver, credits[0]
}

// An explicit size resolves the profile ladder, which is {500, 300} — headshots
// have no wide rung, so large lands on the same key as medium.
func TestPersonCreditPhotoHonorsImageSize(t *testing.T) {
	tests := []struct {
		size        imagesize.Size
		wantPath    string
		wantVariant string
	}{
		{imagesize.Small, "tmdb/people/287/profile/w200.abc123.webp", "card"},
		{imagesize.Medium, "tmdb/people/287/profile/w500.abc123.webp", "featured"},
		{imagesize.Large, "tmdb/people/287/profile/w500.abc123.webp", "large"},
		{imagesize.Original, testPhotoPath, "original"},
	}
	for _, tt := range tests {
		t.Run(string(tt.size), func(t *testing.T) {
			resolver, credit := personCreditPhoto(t, tt.size)
			if resolver.path != tt.wantPath {
				t.Errorf("resolved path = %q, want %q", resolver.path, tt.wantPath)
			}
			if resolver.variant != tt.wantVariant {
				t.Errorf("resolver variant = %q, want %q", resolver.variant, tt.wantVariant)
			}
			if credit.PhotoURL == "" {
				t.Error("PhotoURL is empty")
			}
		})
	}
}

// A photo width overrides image_size for headshots alone.
func TestPersonCreditPhotoFollowsPhotoWidth(t *testing.T) {
	resolver := &recordingCatalogImageResolver{}
	detail := &DetailService{}
	detail.SetImageResolver(resolver)
	detail.personCredits(
		context.Background(),
		[]models.ItemPerson{{Person: models.Person{ID: 287, Name: "Brad Pitt", PhotoPath: testPhotoPath}}},
		AccessFilter{ImageSize: imagesize.Large, ImageWidths: imagesize.Widths{Photo: 200, Backdrop: 2688}},
	)
	if want := "tmdb/people/287/profile/w200.abc123.webp"; resolver.path != want {
		t.Errorf("resolved path = %q, want %q", resolver.path, want)
	}
	// A plugin's card headshot is softer than a cast card, so a width short of
	// the original keeps the large hint.
	if resolver.variant != imagesize.PluginVariantLarge {
		t.Errorf("resolver variant = %q, want %q", resolver.variant, imagesize.PluginVariantLarge)
	}
}

type recordingCatalogImageResolver struct {
	path    string
	variant string
}

func (r *recordingCatalogImageResolver) ResolveImageURL(_ context.Context, path string, variant string) string {
	r.path = path
	r.variant = variant
	return "resolved://" + path
}

func (r *recordingCatalogImageResolver) ResolveImageURLs(_ context.Context, paths []string, variant string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, path := range paths {
		out[path] = r.ResolveImageURL(context.Background(), path, variant)
	}
	return out
}
