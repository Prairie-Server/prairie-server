package subtitles

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// defaultRateWait and defaultQuotaWait apply when a provider doesn't say
	// how long its limit lasts.
	defaultRateWait  = time.Minute
	defaultQuotaWait = time.Hour
	// maxLimitWait bounds what a provider can claim, so a bad answer can't
	// keep it out of use for good.
	maxLimitWait = 24 * time.Hour
)

var quotaRenewal = regexp.MustCompile(`(?i)(?:(\d{1,3}) hours?(?: and|,)? )?(\d{1,3}) minutes?`)

// LimitError means a provider refused a request because its request rate or
// download allowance is used up.
type LimitError struct {
	// RetryAfter is how long the limit still lasts.
	RetryAfter time.Duration
	message    string
}

func (e *LimitError) Error() string { return e.message }

// ProviderStatusError describes a provider's unsuccessful response. It is a
// *LimitError when the provider said a limit was reached.
func ProviderStatusError(operation string, resp *http.Response) error {
	body := ProviderErrorBody(resp.Body)
	message := fmt.Sprintf("%s returned %d: %s", operation, resp.StatusCode, body)

	var detail struct {
		Message    string  `json:"message"`
		RetryAfter float64 `json:"retryAfter"`
		ResetTime  string  `json:"reset_time_utc"`
	}
	// A body that isn't this JSON leaves the fields zero.
	_ = json.Unmarshal([]byte(body), &detail)

	resetTime, _ := time.Parse(time.RFC3339, detail.ResetTime) // Zero when absent.

	wait := defaultRateWait
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
	case resp.StatusCode == http.StatusNotAcceptable && strings.Contains(strings.ToLower(detail.Message), "quota"):
		// OpenSubtitles answers 406 once the day's downloads are used up.
		wait = defaultQuotaWait
	default:
		return errors.New(message)
	}

	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		wait = time.Duration(min(seconds, int(maxLimitWait/time.Second))) * time.Second
	} else if detail.RetryAfter > 0 {
		wait = time.Duration(min(detail.RetryAfter, maxLimitWait.Seconds()) * float64(time.Second))
	} else if until := time.Until(resetTime); until > 0 {
		wait = until
	} else if match := quotaRenewal.FindStringSubmatch(detail.Message); match != nil {
		hours, _ := strconv.Atoi(match[1]) // Empty when only minutes are left.
		minutes, _ := strconv.Atoi(match[2])
		// The answer is rounded down to the minute.
		wait = time.Duration(hours)*time.Hour + time.Duration(minutes+1)*time.Minute
	}
	return &LimitError{RetryAfter: min(wait, maxLimitWait), message: message}
}
