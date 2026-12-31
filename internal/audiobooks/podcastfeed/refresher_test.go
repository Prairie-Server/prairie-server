package podcastfeed

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type stubStore struct {
	existing map[string]string
	episodes []PodcastEpisode
	lastErr  string
}

func (s *stubStore) ListPodcastFeeds(context.Context) ([]PodcastFeed, error) { return nil, nil }

func (s *stubStore) GetEpisodeIDsByGUID(context.Context, string, []string) (map[string]string, error) {
	return s.existing, nil
}

func (s *stubStore) UpsertPodcastEpisode(_ context.Context, e PodcastEpisode) error {
	s.episodes = append(s.episodes, e)
	return nil
}

func (s *stubStore) MarkFeedRefreshed(_ context.Context, _ string, lastError string) error {
	s.lastErr = lastError
	return nil
}

func refreshBody(t *testing.T, store *stubStore, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return New().WithHTTPClient(srv.Client()).RefreshOne(
		context.Background(), store, PodcastFeed{MediaItemID: "series-1", FeedURL: srv.URL},
	)
}

const rssHeader = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"
  xmlns:media="http://search.yahoo.com/mrss/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
<channel><title>Show</title><link>https://example.com/show/</link>`

const rssFooter = `</channel></rss>`

const audioEnclosure = `<enclosure url="https://cdn.example.com/a.mp3" type="audio/mpeg" length="123"/>`

func refreshItem(t *testing.T, item string) []PodcastEpisode {
	t.Helper()
	store := &stubStore{}
	if err := refreshBody(t, store, rssHeader+"<item>"+item+"</item>"+rssFooter); err != nil {
		t.Fatalf("RefreshOne: %v", err)
	}
	return store.episodes
}

func TestRefreshOneMapsEpisode(t *testing.T) {
	store := &stubStore{existing: map[string]string{"ep-1": "stored-id"}}
	err := refreshBody(t, store, rssHeader+`<item>
<title>Pilot &amp; more</title><guid isPermaLink="false"> ep-1 </guid>
<link>https://example.com/ep-1</link><description>About the pilot</description>
<pubDate>Tue, 02 Jan 2024 10:00:00 +0200</pubDate>`+audioEnclosure+`
<itunes:duration>01:02:03</itunes:duration><itunes:season>2</itunes:season>
<itunes:episode>7</itunes:episode><itunes:image href="https://cdn.example.com/a.jpg"/>
</item>`+rssFooter)
	if err != nil {
		t.Fatalf("RefreshOne: %v", err)
	}
	if store.lastErr != "" {
		t.Errorf("last refresh error = %q, want none", store.lastErr)
	}
	if len(store.episodes) != 1 {
		t.Fatalf("got %d episodes, want 1", len(store.episodes))
	}
	got := store.episodes[0]
	wantDate := time.Date(2024, 1, 2, 8, 0, 0, 0, time.UTC)
	if got.PublishedAt == nil || !got.PublishedAt.Equal(wantDate) {
		t.Errorf("PublishedAt = %v, want %v", got.PublishedAt, wantDate)
	}
	got.PublishedAt = nil
	want := PodcastEpisode{
		ContentID: "stored-id", SeriesID: "series-1", GUID: "ep-1",
		Title: "Pilot & more", Overview: "About the pilot",
		AudioURL: "https://cdn.example.com/a.mp3", DurationSeconds: 3723,
		EpisodeNumber: 7, SeasonNumber: 2, StillPath: "https://cdn.example.com/a.jpg",
	}
	if got != want {
		t.Errorf("episode = %+v, want %+v", got, want)
	}
}

// Stored episodes are looked up by GUID, so a parser that rewrites it would
// duplicate every episode of a feed on its next refresh.
func TestRefreshOneKeepsEpisodeIdentity(t *testing.T) {
	tests := []struct{ name, item, want string }{
		{"opaque", `<guid isPermaLink="false">abc/123?x=1&amp;y=2</guid>`, "abc/123?x=1&y=2"},
		{"permalink", `<guid isPermaLink="true">https://EXAMPLE.com/a%20b/</guid>`, "https://EXAMPLE.com/a%20b/"},
		{"relative without permalink flag", `<guid>/episodes/1</guid>`, "/episodes/1"},
		{"relative under xml:base", `<guid xml:base="https://example.com/x/">episodes/1</guid>`, "episodes/1"},
		{"cdata", `<guid><![CDATA[ id <1> ]]></guid>`, "id <1>"},
		{"link when guid missing", `<link>https://example.com/ep?id=1&amp;b=2</link>`, "https://example.com/ep?id=1&b=2"},
		{"link when guid blank", `<guid> </guid><link>https://example.com/ep</link>`, "https://example.com/ep"},
		{"relative link when guid missing", `<link>/ep/1</link>`, "/ep/1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refreshItem(t, "<title>T</title>"+tt.item+audioEnclosure)
			if len(got) != 1 || got[0].GUID != tt.want {
				t.Fatalf("episodes = %+v, want one with GUID %q", got, tt.want)
			}
		})
	}
}

func TestRefreshOneSkipsItemsItCannotPlay(t *testing.T) {
	tests := []struct{ name, item string }{
		{"no enclosure", `<title>T</title><guid>1</guid>`},
		{"video only", `<title>T</title><guid>1</guid><enclosure url="https://e.com/a.mp4" type="video/mp4"/>`},
		{"no identity", `<title>T</title>` + audioEnclosure},
		{"no title", `<guid>1</guid>` + audioEnclosure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := refreshItem(t, tt.item); len(got) != 0 {
				t.Fatalf("episodes = %+v, want none", got)
			}
		})
	}
}

func TestRefreshOneOptionalFields(t *testing.T) {
	const base = `<title>T</title><guid>1</guid>`
	tests := []struct {
		name, item string
		want       PodcastEpisode
	}{
		{"nothing optional", audioEnclosure, PodcastEpisode{}},
		{"unparseable date and numbers", audioEnclosure + `<pubDate>soon</pubDate><itunes:duration>long</itunes:duration>
<itunes:episode>two</itunes:episode>`, PodcastEpisode{}},
		{"seconds duration", audioEnclosure + `<itunes:duration>754</itunes:duration>`, PodcastEpisode{DurationSeconds: 754}},
		{"minutes duration", audioEnclosure + `<itunes:duration>12:34</itunes:duration>`, PodcastEpisode{DurationSeconds: 754}},
		{"itunes summary as overview", audioEnclosure + `<itunes:summary>Sum</itunes:summary>`, PodcastEpisode{Overview: "Sum"}},
		{"media thumbnail as cover", audioEnclosure + `<media:thumbnail url="https://e.com/t.jpg"/>`, PodcastEpisode{StillPath: "https://e.com/t.jpg"}},
		{"image in show notes as cover", audioEnclosure + `<description><![CDATA[<p><img src="https://e.com/d.jpg"></p>]]></description>`,
			PodcastEpisode{Overview: `<p><img src="https://e.com/d.jpg"></p>`, StillPath: "https://e.com/d.jpg"}},
		{"cover element wins over show notes", audioEnclosure + `<itunes:image href="https://e.com/i.jpg"/><content:encoded><![CDATA[<img src="https://e.com/c.jpg">]]></content:encoded>`,
			PodcastEpisode{StillPath: "https://e.com/i.jpg"}},
		{"full show notes before description", audioEnclosure + `<description>D</description><content:encoded><![CDATA[<img alt="x"><img src="https://e.com/c.jpg"/>]]></content:encoded>`,
			PodcastEpisode{Overview: "D", StillPath: "https://e.com/c.jpg"}},
		{"audio after video", `<enclosure url="https://e.com/a.mp4" type="video/mp4"/>` + audioEnclosure, PodcastEpisode{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refreshItem(t, base+tt.item)
			if len(got) != 1 {
				t.Fatalf("got %d episodes, want 1", len(got))
			}
			want := tt.want
			want.ContentID, want.SeriesID, want.GUID, want.Title = got[0].ContentID, "series-1", "1", "T"
			want.AudioURL = "https://cdn.example.com/a.mp3"
			if got[0] != want {
				t.Fatalf("episode = %+v, want %+v", got[0], want)
			}
		})
	}
}

func TestRefreshOneReadsAtom(t *testing.T) {
	store := &stubStore{}
	err := refreshBody(t, store, `<feed xmlns="http://www.w3.org/2005/Atom"><title>Show</title><id>show</id>
<entry><title>One</title><id>tag:example.com,2024:1</id><published>2024-01-02T08:00:00Z</published><summary>S</summary>
<link rel="enclosure" type="audio/mpeg" href="https://cdn.example.com/a.mp3"/></entry></feed>`)
	if err != nil {
		t.Fatalf("RefreshOne: %v", err)
	}
	if len(store.episodes) != 1 {
		t.Fatalf("got %d episodes, want 1", len(store.episodes))
	}
	got := store.episodes[0]
	if got.GUID != "tag:example.com,2024:1" || got.AudioURL != "https://cdn.example.com/a.mp3" ||
		got.Overview != "S" || got.PublishedAt == nil {
		t.Errorf("episode = %+v", got)
	}
}

func TestRefreshOneRecordsParseFailure(t *testing.T) {
	store := &stubStore{}
	if err := refreshBody(t, store, "<html><body>Not a feed</body></html>"); err == nil {
		t.Fatal("RefreshOne succeeded on an HTML page")
	}
	if store.lastErr == "" || len(store.episodes) != 0 {
		t.Errorf("last error = %q, episodes = %d; want an error and no episodes", store.lastErr, len(store.episodes))
	}
}
