package apiv2

import (
	"encoding/json"
	"testing"

	mediarequests "github.com/prairie-server/prairie-server/internal/requests"
)

func TestRequestMediaDetailVideos(t *testing.T) {
	for _, tt := range []struct {
		name   string
		videos []mediarequests.MediaVideo
		want   string
	}{
		{"none is an empty list", nil, `[]`},
		{"trailer", []mediarequests.MediaVideo{
			{Kind: "trailer", Site: "youtube", SiteKey: "main", Name: "Official Trailer", Language: "en", IsOfficial: true},
		}, `[{"kind":"trailer","site":"youtube","site_key":"main","name":"Official Trailer","language":"en","is_official":true}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(requestMediaDetailOf(&mediarequests.MediaDetail{Videos: tt.videos}).Videos)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("videos = %s, want %s", got, tt.want)
			}
		})
	}
}
