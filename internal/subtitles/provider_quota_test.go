package subtitles

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProviderStatusError(t *testing.T) {
	const quota = `{"message":"You have downloaded your allowed 20 subtitles for 24h.Your quota will be renewed in 04 hours and 31 minutes"}`
	for _, tc := range []struct {
		name   string
		status int
		header string
		body   string
		want   time.Duration // Zero when it isn't a limit.
	}{
		{"quota text", http.StatusNotAcceptable, "", quota, 4*time.Hour + 32*time.Minute},
		{"quota with an unreadable reset time", http.StatusNotAcceptable, "", `{"reset_time_utc":"soon",` + quota[1:], 4*time.Hour + 32*time.Minute},
		{"quota without a time", http.StatusNotAcceptable, "", `{"message":"Quota reached"}`, defaultQuotaWait},
		{"rate limit body", http.StatusTooManyRequests, "", `{"retryAfter":2}`, 2 * time.Second},
		{"rate limit header", http.StatusTooManyRequests, "30", `{"retryAfter":2}`, 30 * time.Second},
		{"rate limit without a time", http.StatusTooManyRequests, "", "slow down", defaultRateWait},
		{"absurd wait", http.StatusTooManyRequests, "", `{"retryAfter":1e12}`, maxLimitWait},
		{"other 406", http.StatusNotAcceptable, "", `{"message":"Invalid file_id"}`, 0},
		{"server error", http.StatusInternalServerError, "30", quota, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			if tc.header != "" {
				resp.Header.Set("Retry-After", tc.header)
			}
			err := ProviderStatusError("search", resp)
			if !strings.HasPrefix(err.Error(), "search returned ") {
				t.Errorf("message = %q", err)
			}
			var got time.Duration
			if limit, ok := errors.AsType[*LimitError](err); ok {
				got = limit.RetryAfter
			}
			if got != tc.want {
				t.Errorf("limit = %v, want %v", got, tc.want)
			}
		})
	}
}
