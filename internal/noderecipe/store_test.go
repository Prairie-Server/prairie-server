package noderecipe

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/prairie-server/prairie-server/internal/playback"
)

// The two key spaces share one implementation, so nothing but the prefix may
// distinguish them: a proxy grant must never resolve a node recipe, and the
// transcode node's reconstruct lookup must never resolve a grant.
func TestProxyGrantStoreIsolatesItsKeySpace(t *testing.T) {
	grants := NewProxyGrantStore(nil, 0)
	if got := grants.key("abc"); got != "silo:proxygrant:abc" {
		t.Fatalf("proxy grant key(abc) = %q, want silo:proxygrant:abc", got)
	}
	if grants.key("abc") == NewStore(nil, 0).key("abc") {
		t.Fatal("proxy grants and node recipes share a key")
	}
	if grants.ttl != DefaultTTL {
		t.Fatalf("proxy grant ttl = %v, want %v", grants.ttl, DefaultTTL)
	}
	sessions := NewSessionRecipeStore(nil, 0)
	if got := sessions.key("abc"); got != "prairie:sessionrecipe:abc" {
		t.Fatalf("session recipe key(abc) = %q, want prairie:sessionrecipe:abc", got)
	}
	if sessions.key("abc") == grants.key("abc") || sessions.key("abc") == NewStore(nil, 0).key("abc") {
		t.Fatal("session recipes share a key with another key space")
	}
}

// The session-recipe reader must tell a Redis outage from a missing session:
// answering an outage as "gone" makes a client tear its playback down. Get
// keeps failing closed for the node and proxy readers.
func TestLookupReportsAnUnreachableRedis(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 200 * time.Millisecond, DialerRetries: 1, MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	store := NewSessionRecipeStore(client, time.Minute)

	if card, ok, err := store.Lookup(context.Background(), "sid"); err == nil || ok || card != nil {
		t.Fatalf("Lookup against unreachable Redis = (%v, %v, %v), want an error", card, ok, err)
	}
	if card, ok := store.Get(context.Background(), "sid"); ok || card != nil {
		t.Fatalf("Get against unreachable Redis = (%v, %v), want a miss", card, ok)
	}
}

// A Dolby Vision PQ card must not ride in an envelope an older reader accepts:
// that reader would drop the reshape and encode the P5 stream as plain HEVC.
func TestDolbyVisionPQRecipeEnvelopeFailsClosedOnOlderReaders(t *testing.T) {
	for _, card := range []playback.RecipeCard{
		{
			SessionID: "sid", PlayMethod: playback.PlayTranscode,
			InputPath: "/media/movie.mkv", SegmentDuration: 4, TargetCodecVideo: "hevc",
			DolbyVisionToPQ: true,
		},
		{
			SessionID: "sid", PlayMethod: playback.PlayTranscode, TranscodeAudio: true,
			InputPath: "/media/movie.mkv", SegmentDuration: 4, TargetCodecVideo: "hevc",
			TargetCodecAudio: "aac", SourceAudioChannels: 6, TargetAudioChannels: 2, DolbyVisionToPQ: true,
		},
	} {
		data, err := marshalCard(card)
		if err != nil {
			t.Fatal(err)
		}
		var header map[string]json.RawMessage
		if err := json.Unmarshal(data, &header); err != nil {
			t.Fatal(err)
		}
		if _, ok := header["audio_recipe"]; ok {
			t.Fatalf("Dolby Vision PQ card used the audio envelope an older reader accepts: %s", data)
		}
		if _, ok := header["tone_map_recipe"]; ok {
			t.Fatalf("Dolby Vision PQ card used the tone-map envelope: %s", data)
		}
		var version int
		if err := json.Unmarshal(header["version"], &version); err != nil || version != dolbyVisionRecipeEnvelopeVersion {
			t.Fatalf("envelope version = %s, want %d", header["version"], dolbyVisionRecipeEnvelopeVersion)
		}
		decoded, ok := unmarshalCard(data)
		if !ok || !reflect.DeepEqual(decoded, card) {
			t.Fatalf("current decode = (%+v, %v), want original card", decoded, ok)
		}
	}
}
