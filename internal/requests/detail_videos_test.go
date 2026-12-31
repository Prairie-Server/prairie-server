package requests

import (
	"context"
	"slices"
	"testing"

	"github.com/prairie-server/prairie-server/internal/metadata/tmdb"
)

func TestGetDetailCarriesVideos(t *testing.T) {
	store := newFakeStore()
	store.settings.RequestsEnabled = true
	client := &certTMDBClient{fakeTMDBClient: fakeTMDBClient{detail: &tmdb.MediaDetail{
		MediaType: "movie",
		ID:        42,
		Title:     "Movie",
		Videos: []tmdb.Video{
			{Kind: "trailer", Site: "youtube", SiteKey: "main", Name: "Official Trailer", Language: "en", Official: true},
			{Kind: "clip", Site: "youtube", SiteKey: "clip"},
		},
	}}}
	service := newRatedService(store, client, nil, "")

	detail, err := service.GetDetail(context.Background(), testViewer(1), MediaTypeMovie, 42)
	if err != nil {
		t.Fatalf("GetDetail: %v", err)
	}
	want := []MediaVideo{
		{Kind: "trailer", Site: "youtube", SiteKey: "main", Name: "Official Trailer", Language: "en", IsOfficial: true},
		{Kind: "clip", Site: "youtube", SiteKey: "clip"},
	}
	if !slices.Equal(detail.Videos, want) {
		t.Errorf("videos = %+v, want %+v", detail.Videos, want)
	}
}
