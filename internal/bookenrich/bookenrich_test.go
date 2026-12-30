package bookenrich

import (
	"context"
	"testing"

	"github.com/prairie-server/prairie-server/internal/metadata"
)

type recordingEnqueuer struct {
	inputs []metadata.EnqueueImageCacheJobInput
}

func (r *recordingEnqueuer) Enqueue(_ context.Context, in metadata.EnqueueImageCacheJobInput) error {
	r.inputs = append(r.inputs, in)
	return nil
}

func (r *recordingEnqueuer) EnqueueBatch(_ context.Context, in []metadata.EnqueueImageCacheJobInput) (int, error) {
	r.inputs = append(r.inputs, in...)
	return len(in), nil
}

// Enrichment replaces a stored cover with the provider's URL. The finished job
// of the earlier copy is kept, so without a requeue the cover would never be
// cached again.
func TestEnqueueArtworkRequeuesFinishedJobs(t *testing.T) {
	jobs := &recordingEnqueuer{}
	Kind{ArtworkProviderID: "manga-metadata"}.EnqueueArtwork(context.Background(), jobs, "book", &metadata.MetadataResult{
		PosterPath:   "https://img.example.org/cover.jpg",
		BackdropPath: "https://img.example.org/banner.jpg",
	})
	if len(jobs.inputs) != 2 {
		t.Fatalf("queued %d images, want 2", len(jobs.inputs))
	}
	for _, in := range jobs.inputs {
		if !in.RequeueSucceeded {
			t.Errorf("%s does not requeue a finished job", in.ImageType)
		}
	}
}

func TestPositiveEnvReadsBothBrandSpellings(t *testing.T) {
	t.Setenv("PRAIRIE_EXAMPLE_WORKERS", "")
	t.Setenv("SILO_EXAMPLE_WORKERS", "3")
	if got := PositiveEnv("PRAIRIE_EXAMPLE_WORKERS", 7); got != 3 {
		t.Fatalf("legacy spelling: got %d, want 3", got)
	}
	t.Setenv("PRAIRIE_EXAMPLE_WORKERS", "5")
	if got := PositiveEnv("PRAIRIE_EXAMPLE_WORKERS", 7); got != 5 {
		t.Fatalf("both set: got %d, want 5", got)
	}
	t.Setenv("PRAIRIE_EXAMPLE_WORKERS", "-1")
	if got := PositiveEnv("PRAIRIE_EXAMPLE_WORKERS", 7); got != 7 {
		t.Fatalf("invalid value: got %d, want 7", got)
	}
}
