package notifications

import (
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/httpheaders"
)

const (
	testMovieTitle  = "Dune"
	testSeriesTitle = "Severance"
)

func TestServerChannelHeadersSigned(t *testing.T) {
	body := []byte(`{"event":"content.added"}`)
	now := time.Unix(1_700_000_000, 0)
	headers := serverChannelHeaders(ServerChannelEventContentAdded, "chan-1", "secret", now, body)
	if headers[httpheaders.HeaderEvent] != ServerChannelEventContentAdded {
		t.Fatalf("unexpected event header %q", headers[httpheaders.HeaderEvent])
	}
	if headers[httpheaders.HeaderChannelID] != "chan-1" {
		t.Fatalf("unexpected channel header %q", headers[httpheaders.HeaderChannelID])
	}
	want := SignGenericWebhook("secret", now.Unix(), body)
	if headers[httpheaders.HeaderSignature] != want {
		t.Fatalf("signature mismatch: %q != %q", headers[httpheaders.HeaderSignature], want)
	}
}
