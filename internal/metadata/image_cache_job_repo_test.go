package metadata

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestImageCacheLeaseDurationIsBounded(t *testing.T) {
	if ImageCacheLeaseDuration != 15*time.Minute {
		t.Fatalf("ImageCacheLeaseDuration = %s, want 15m", ImageCacheLeaseDuration)
	}
	body, err := os.ReadFile("image_cache_job_repo.go")
	if err != nil {
		t.Fatalf("read image_cache_job_repo.go: %v", err)
	}
	sql := string(body)
	if !strings.Contains(sql, "worker lease expired too many times") {
		t.Fatal("expired running reclaim must park jobs that exhaust lease-expiry attempts")
	}
	if !strings.Contains(sql, "AND locked_at < NOW() - $1::interval") {
		t.Fatal("stale running reclaim must key off locked_at lease expiry")
	}
	if !strings.Contains(sql, "ORDER BY next_attempt_at ASC, id ASC") {
		t.Fatal("ClaimDue must order by next_attempt_at so deferred jobs wait their turn")
	}
}

func TestClassifyImageCacheFailureParksExhaustedTransientErrorRecoverably(t *testing.T) {
	got := classifyImageCacheFailure(imageCacheMaxAttempts-1, "temporary network error")
	if got.status != ImageCacheStatusFailed {
		t.Fatalf("status = %q, want %q", got.status, ImageCacheStatusFailed)
	}
	if got.attempt != imageCacheMaxAttempts {
		t.Fatalf("attempt = %d, want %d", got.attempt, imageCacheMaxAttempts)
	}
	if got.retryDelay != imageCacheFailedCooldown {
		t.Fatalf("retry delay = %s, want the recoverable cooldown %s", got.retryDelay, imageCacheFailedCooldown)
	}
	if got.retryDelay >= imageCachePermanentPark {
		t.Fatal("an outage must not park a job past the recovery window")
	}
}

func TestClassifyImageCacheFailureTombstonesExhaustedStableFailure(t *testing.T) {
	got := classifyImageCacheFailure(
		imageCacheMaxAttempts-1,
		"imagecache: download https://example.invalid/missing.jpg: unexpected status 404",
	)
	if got.status != ImageCacheStatusFailed {
		t.Fatalf("status = %q, want %q", got.status, ImageCacheStatusFailed)
	}
	if got.retryDelay != imageCachePermanentPark {
		t.Fatalf("retry delay = %s, want the permanent park %s", got.retryDelay, imageCachePermanentPark)
	}
}
