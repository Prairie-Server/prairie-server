package imagecache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/image/webp"

	"github.com/prairie-server/prairie-server/internal/artworkkey"
	"github.com/prairie-server/prairie-server/internal/blobstore"
	"github.com/prairie-server/prairie-server/internal/imageutil"
	"github.com/prairie-server/prairie-server/internal/metadata"
	"github.com/prairie-server/prairie-server/internal/netguard"
)

const (
	testTMDBProviderID    = "tmdb"
	testMoviesContentType = "movies"
)

// makeTestJPEG generates a minimal solid-color JPEG for use in tests.
func makeTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 400, 600))
	for y := range 600 {
		for x := range 400 {
			img.SetRGBA(x, y, color.RGBA{R: 100, G: 149, B: 237, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("makeTestJPEG: encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("makeTestPNG: encode: %v", err)
	}
	return buf.Bytes()
}

// mockS3 records all PutObject calls for test assertions.
type mockS3 struct {
	mu                    sync.Mutex
	calls                 []putCall
	bucket                string
	putErr                error // if non-nil, returned for every PutObject call
	failuresBeforeSuccess int
	existing              map[string]bool
	existsErr             error
	existsCalls           []string
}

type putCall struct {
	bucket string
	key    string
	size   int
	data   []byte
}

type trackedRevision struct {
	originalPath string
	imageType    string
	objectKeys   []string
}

type recordingRevisionTracker struct {
	mu    sync.Mutex
	calls []trackedRevision
	err   error
}

func (t *recordingRevisionTracker) TrackArtworkRevision(_ context.Context, originalPath, imageType string, objectKeys []string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = append(t.calls, trackedRevision{
		originalPath: originalPath,
		imageType:    imageType,
		objectKeys:   append([]string(nil), objectKeys...),
	})
	return t.err
}

func (t *recordingRevisionTracker) recorded() []trackedRevision {
	t.mu.Lock()
	defer t.mu.Unlock()
	result := make([]trackedRevision, len(t.calls))
	copy(result, t.calls)
	return result
}

func (m *mockS3) PutObject(_ context.Context, bucket, key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failuresBeforeSuccess > 0 {
		m.failuresBeforeSuccess--
		return errors.New("temporary s3 failure")
	}
	if m.putErr != nil {
		return m.putErr
	}
	copied := append([]byte(nil), data...)
	m.calls = append(m.calls, putCall{bucket: bucket, key: key, size: len(data), data: copied})
	return nil
}

func (m *mockS3) Get(_ context.Context, key string) (io.ReadCloser, blobstore.ObjectInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if c.key == key {
			return io.NopCloser(bytes.NewReader(append([]byte(nil), c.data...))), blobstore.ObjectInfo{Key: key, Size: int64(len(c.data))}, nil
		}
	}
	return nil, blobstore.ObjectInfo{}, fmt.Errorf("mockS3: object not found: %s", key)
}

func (m *mockS3) Put(ctx context.Context, key string, data []byte) error {
	return m.PutObject(ctx, m.bucket, key, data)
}
func (m *mockS3) Bucket() string { return m.bucket }
func (m *mockS3) Matches(ctx context.Context, key string, data []byte) (bool, error) {
	return m.ObjectMatches(ctx, m.bucket, key, data)
}

// ObjectMatches treats keys registered via setExisting as content matches;
// real content verification is exercised against the s3client implementation.
func (m *mockS3) ObjectMatches(_ context.Context, _ string, key string, _ []byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.existsCalls = append(m.existsCalls, key)
	if m.existsErr != nil {
		return false, m.existsErr
	}
	return m.existing[key], nil
}

func (m *mockS3) keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, len(m.calls))
	for i, c := range m.calls {
		keys[i] = c.key
	}
	return keys
}

func (m *mockS3) objectData(key string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if c.key == key {
			return c.data
		}
	}
	return nil
}

func (m *mockS3) checkedKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, len(m.existsCalls))
	copy(keys, m.existsCalls)
	return keys
}

func (m *mockS3) resetCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = nil
	m.existsCalls = nil
}

func TestCacheBytesTracksExactRevisionBeforeUpload(t *testing.T) {
	s3 := &mockS3{bucket: "artwork"}
	tracker := &recordingRevisionTracker{}
	cacher := newWithHTTPClient(s3, nil)
	cacher.SetArtworkRevisionTracker(tracker)

	result, err := cacher.CacheBytes(context.Background(), makeTestJPEG(t), CacheRequest{
		ProviderID:  testTMDBProviderID,
		ContentType: testMoviesContentType,
		ContentID:   "335984",
		ImageType:   metadata.ImagePoster,
	})
	if err != nil {
		t.Fatalf("CacheBytes: %v", err)
	}
	cacher.WaitAVIFBackfill()

	calls := tracker.recorded()
	if len(calls) != 1 {
		t.Fatalf("tracker calls = %d, want 1", len(calls))
	}
	if calls[0].originalPath != result.OriginalPath {
		t.Fatalf("tracked original = %q, want %q", calls[0].originalPath, result.OriginalPath)
	}
	if calls[0].imageType != "poster" {
		t.Fatalf("tracked image type = %q, want poster", calls[0].imageType)
	}
	wantKeys := make([]string, 0, len(result.VariantPaths)*2)
	for name, key := range result.VariantPaths {
		wantKeys = append(wantKeys, key)
		// original.avif is intentionally not tracked: GenerateAVIFSiblings
		// skips AVIF for the original key.
		if name == artworkkey.OriginalVariant {
			continue
		}
		wantKeys = append(wantKeys, artworkkey.WebPAVIFSibling(key))
	}
	sort.Strings(wantKeys)
	if !slices.Equal(calls[0].objectKeys, wantKeys) {
		t.Fatalf("tracked keys = %v, want %v", calls[0].objectKeys, wantKeys)
	}
}

func TestCacheBytesDoesNotUploadWhenRevisionTrackingFails(t *testing.T) {
	s3 := &mockS3{bucket: "artwork"}
	tracker := &recordingRevisionTracker{err: errors.New("registry unavailable")}
	cacher := newWithHTTPClient(s3, nil)
	cacher.SetArtworkRevisionTracker(tracker)

	_, err := cacher.CacheBytes(context.Background(), makeTestJPEG(t), CacheRequest{
		ProviderID:  testTMDBProviderID,
		ContentType: testMoviesContentType,
		ContentID:   "335984",
		ImageType:   metadata.ImagePoster,
	})
	if err == nil || !strings.Contains(err.Error(), "track artwork revision") {
		t.Fatalf("CacheBytes error = %v, want tracking failure", err)
	}
	if got := len(s3.keys()); got != 0 {
		t.Fatalf("uploaded objects = %d, want 0", got)
	}
}

func hasKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

// startImageServer starts an httptest server that serves JPEG data.
// If statusCode != 200, it returns that status with an empty body.
func startImageServer(t *testing.T, data []byte, statusCode int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if statusCode != http.StatusOK {
			w.WriteHeader(statusCode)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Without private access the cache refuses a local-network source, including
// a host name that only resolves to one when the transport dials it. With
// private access it still refuses a blocked address such as cloud metadata.
func TestCacheRefusesPrivateSources(t *testing.T) {
	srv := startImageServer(t, makeTestJPEG(t), http.StatusOK)
	for _, tc := range []struct {
		name          string
		sourceURL     string
		privateAccess bool
		want          error
	}{
		{"local network", srv.URL + "/poster.jpg", false, netguard.ErrPrivateDestination},
		{"host resolving to local network", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/poster.jpg", false, netguard.ErrPrivateDestination},
		{"blocked with private access", "http://169.254.169.254/latest/poster.jpg", true, netguard.ErrBlockedDestination},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.privateAccess {
				ctx = netguard.WithPrivateAccess(ctx)
			}
			s3 := &mockS3{bucket: "media"}
			_, err := New(s3).Cache(ctx, CacheRequest{
				SourceURL:   tc.sourceURL,
				ProviderID:  "tmdb",
				ContentType: "movies",
				ContentID:   "550",
				ImageType:   metadata.ImagePoster,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("Cache error = %v, want %v", err, tc.want)
			}
			if got := s3.keys(); len(got) != 0 {
				t.Fatalf("uploaded keys = %v, want none", got)
			}
		})
	}
}

// Provider artwork URLs are untrusted, so the cache refuses every address
// netguard does not class as Public: CGNAT (Tailscale), cloud metadata, and
// NAT64 forms of either. The context is already canceled, so an address the
// check misses fails with context.Canceled instead of being dialed.
func TestCacheRefusesNonPublicSourcesWithoutPrivateAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, host := range []string{
		"100.64.1.1",
		"100.101.102.103",
		"100.100.100.200",
		"198.18.0.1",
		"0.1.2.3",
		"[64:ff9b::a9fe:a9fe]",
		"[64:ff9b::a00:5]",
		"[::ffff:100.64.1.1]",
	} {
		t.Run(host, func(t *testing.T) {
			s3 := &mockS3{bucket: "media"}
			_, err := New(s3).Cache(ctx, CacheRequest{
				SourceURL:   "http://" + host + "/poster.jpg",
				ProviderID:  "tmdb",
				ContentType: "movies",
				ContentID:   "550",
				ImageType:   metadata.ImagePoster,
			})
			if !errors.Is(err, netguard.ErrPrivateDestination) && !errors.Is(err, netguard.ErrBlockedDestination) {
				t.Fatalf("Cache error = %v, want a netguard refusal", err)
			}
		})
	}
}

func TestCacheFetchesLocalNetworkSourceWithPrivateAccess(t *testing.T) {
	srv := startImageServer(t, makeTestJPEG(t), http.StatusOK)
	s3 := &mockS3{bucket: "media"}
	c := New(s3)

	result, err := c.Cache(netguard.WithPrivateAccess(context.Background()), CacheRequest{
		SourceURL:   srv.URL + "/poster.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "550",
		ImageType:   metadata.ImagePoster,
	})
	if err != nil {
		t.Fatalf("Cache with private access: %v", err)
	}
	if result.BasePath != "tmdb/movies/550/poster" {
		t.Fatalf("BasePath = %q, want tmdb/movies/550/poster", result.BasePath)
	}
	if got := s3.keys(); len(got) != 4 {
		t.Fatalf("uploaded keys = %v, want 4 variants", got)
	}
}

func TestCache_Poster(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/poster.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "550",
		ImageType:   metadata.ImagePoster,
	})
	if err != nil {
		t.Fatalf("Cache poster: %v", err)
	}
	c.WaitAVIFBackfill()

	wantBase := "tmdb/movies/550/poster"
	if result.BasePath != wantBase {
		t.Errorf("BasePath = %q, want %q", result.BasePath, wantBase)
	}
	if result.Thumbhash == "" {
		t.Error("Thumbhash is empty")
	}

	keys := s3.keys()
	// Expect 4 WebP variants + 3 AVIF siblings (w500, w300, w200). original stays WebP-only.
	if len(keys) != 7 {
		t.Errorf("expected 7 uploaded objects (webp+display avif), got %d: %v", len(keys), keys)
	}
	for _, variant := range []string{"original", "w500", "w300", "w200"} {
		want := result.VariantPaths[variant]
		if !hasKey(keys, want) {
			t.Errorf("missing S3 key %q in %v", want, keys)
		}
	}
	for _, variant := range []string{"w500", "w300", "w200"} {
		want := result.VariantPaths[variant]
		if !hasKey(keys, artworkkey.WebPAVIFSibling(want)) {
			t.Errorf("missing AVIF sibling for %q in %v", want, keys)
		}
	}
	if hasKey(keys, artworkkey.WebPAVIFSibling(result.VariantPaths["original"])) {
		t.Errorf("unexpected original.avif in %v", keys)
	}
}

func TestCacheSkipsVariantsThatAlreadyExist(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	wantBase := "tmdb/movies/550/poster"
	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	req := CacheRequest{
		SourceURL:   srv.URL + "/poster.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "550",
		ImageType:   metadata.ImagePoster,
	}
	first, err := c.Cache(context.Background(), req)
	if err != nil {
		t.Fatalf("prime immutable variants: %v", err)
	}
	c.WaitAVIFBackfill()
	existing := make([]string, 0, 7)
	for _, variant := range []string{"original", "w500", "w300", "w200"} {
		key := first.VariantPaths[variant]
		existing = append(existing, key)
		if variant == "original" {
			continue
		}
		existing = append(existing, artworkkey.WebPAVIFSibling(key))
	}
	s3.setExisting(existing...)
	s3.resetCalls()
	result, err := c.Cache(context.Background(), req)
	if err != nil {
		t.Fatalf("Cache poster with existing variants: %v", err)
	}
	c.WaitAVIFBackfill()
	if result.BasePath != wantBase {
		t.Fatalf("BasePath = %q, want %q", result.BasePath, wantBase)
	}
	if got := s3.keys(); len(got) != 0 {
		t.Fatalf("uploaded keys = %v, want no writes", got)
	}
	// Sync return counts WebP phase only; AVIF backfill also finds existing objects.
	if result.UploadedVariants != 0 || result.ExistingVariants != 4 {
		t.Fatalf("upload stats = uploaded %d existing %d, want uploaded 0 existing 4", result.UploadedVariants, result.ExistingVariants)
	}
}

func TestCacheDifferentContentCreatesDifferentImmutableRevision(t *testing.T) {
	jpeg := makeTestJPEG(t)
	png := makeTestPNG(t, 400, 600)
	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, http.DefaultClient)
	req := CacheRequest{ProviderID: testTMDBProviderID, ContentType: testMoviesContentType, ContentID: "550", ImageType: metadata.ImagePoster}
	first, err := c.CacheBytes(context.Background(), jpeg, req)
	if err != nil {
		t.Fatalf("cache first poster: %v", err)
	}
	c.WaitAVIFBackfill()
	second, err := c.CacheBytes(context.Background(), png, req)
	if err != nil {
		t.Fatalf("cache replacement poster: %v", err)
	}
	c.WaitAVIFBackfill()
	if first.Revision == second.Revision || first.OriginalPath == second.OriginalPath {
		t.Fatalf("different content reused revision: first=%q second=%q", first.OriginalPath, second.OriginalPath)
	}
	// Two revisions × (4 WebP + 3 display AVIF) = 14 objects.
	if got := s3.keys(); len(got) != 14 {
		t.Fatalf("uploaded keys = %v, want both immutable three-variant revisions with display AVIF siblings", got)
	}
}

func TestCacheUploadsOnlyMissingVariants(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	req := CacheRequest{
		SourceURL:   srv.URL + "/poster.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "550",
		ImageType:   metadata.ImagePoster,
	}
	first, err := c.Cache(context.Background(), req)
	if err != nil {
		t.Fatalf("prime immutable variants: %v", err)
	}
	c.WaitAVIFBackfill()
	s3.setExisting(
		first.VariantPaths["original"],
		first.VariantPaths["w500"],
		artworkkey.WebPAVIFSibling(first.VariantPaths["w500"]),
	)
	s3.resetCalls()
	result, err := c.Cache(context.Background(), req)
	if err != nil {
		t.Fatalf("Cache poster with partial existing variants: %v", err)
	}
	c.WaitAVIFBackfill()
	wantUploads := []string{
		result.VariantPaths["w300"],
		artworkkey.WebPAVIFSibling(result.VariantPaths["w300"]),
		result.VariantPaths["w200"],
		artworkkey.WebPAVIFSibling(result.VariantPaths["w200"]),
	}
	got := s3.keys()
	sort.Strings(got)
	sort.Strings(wantUploads)
	if !slices.Equal(got, wantUploads) {
		t.Fatalf("uploaded keys = %v, want %v", got, wantUploads)
	}
	// Sync return counts WebP phase only (w300+w200 upload, original/w500 existing).
	if result.UploadedVariants != 2 || result.ExistingVariants != 2 {
		t.Fatalf("upload stats = uploaded %d existing %d, want uploaded 2 existing 2", result.UploadedVariants, result.ExistingVariants)
	}
}

// EnsureAVIFSiblings backfills a newly-added ladder rung (the w200 TV rung) for
// artwork cached before the rung existed: the older rungs are already present,
// so only the missing w200 WebP + AVIF are uploaded.
func TestEnsureAVIFSiblingsBackfillsNewWidthRung(t *testing.T) {
	jpeg := makeTestJPEG(t)
	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, http.DefaultClient)

	original := "tmdb/movies/550/poster/original.webp"
	// Seed the stored original so EnsureAVIFSiblings can re-derive the ladder.
	if err := s3.PutObject(context.Background(), "media", original, jpeg); err != nil {
		t.Fatalf("seed original: %v", err)
	}
	// Pre-w200 art already has the w500/w300 rungs (WebP + AVIF).
	s3.setExisting(
		artworkkey.Variant(original, "w500"),
		artworkkey.WebPAVIFSibling(artworkkey.Variant(original, "w500")),
		artworkkey.Variant(original, "w300"),
		artworkkey.WebPAVIFSibling(artworkkey.Variant(original, "w300")),
	)

	if err := c.EnsureAVIFSiblings(context.Background(), original, "poster"); err != nil {
		t.Fatalf("EnsureAVIFSiblings: %v", err)
	}

	// The complete key set must be exactly the seeded original (once) plus the new
	// w200 rung — so a backfill that re-encoded/re-uploaded the immutable original
	// would fail here rather than being filtered out.
	got := s3.keys()
	want := []string{
		original,
		artworkkey.Variant(original, "w200"),
		artworkkey.WebPAVIFSibling(artworkkey.Variant(original, "w200")),
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("uploaded keys = %v, want exactly the original plus the w200 rung %v", got, want)
	}
}

func TestCache_Backdrop(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/backdrop.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "550",
		ImageType:   metadata.ImageBackdrop,
	})
	if err != nil {
		t.Fatalf("Cache backdrop: %v", err)
	}
	c.WaitAVIFBackfill()

	wantBase := "tmdb/movies/550/backdrop"
	if result.BasePath != wantBase {
		t.Errorf("BasePath = %q, want %q", result.BasePath, wantBase)
	}

	keys := s3.keys()
	// Expect 5 WebP variants + 4 AVIF siblings (display ladder only).
	if len(keys) != 9 {
		t.Errorf("expected 9 uploaded objects (webp+display avif), got %d: %v", len(keys), keys)
	}
	for _, variant := range []string{"original", "w2560", "w1920", "w1280", "w300"} {
		want := result.VariantPaths[variant]
		if !hasKey(keys, want) {
			t.Errorf("missing S3 key %q in %v", want, keys)
		}
	}
	for _, variant := range []string{"w2560", "w1920", "w1280", "w300"} {
		want := result.VariantPaths[variant]
		if !hasKey(keys, artworkkey.WebPAVIFSibling(want)) {
			t.Errorf("missing AVIF sibling for %q in %v", want, keys)
		}
	}
	if hasKey(keys, artworkkey.WebPAVIFSibling(result.VariantPaths["original"])) {
		t.Errorf("unexpected original.avif in %v", keys)
	}
	// Must not have w500
	if _, ok := result.VariantPaths["w500"]; ok {
		t.Error("backdrop should not have w500 variant")
	}
}

func TestCache_Logo(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/logo.png",
		ProviderID:  "tmdb",
		ContentType: "series",
		ContentID:   "1396",
		ImageType:   metadata.ImageLogo,
	})
	if err != nil {
		t.Fatalf("Cache logo: %v", err)
	}
	c.WaitAVIFBackfill()

	wantBase := "tmdb/series/1396/logo"
	if result.BasePath != wantBase {
		t.Errorf("BasePath = %q, want %q", result.BasePath, wantBase)
	}

	keys := s3.keys()
	// Expect 2 WebP variants + 1 AVIF sibling (w500 only) — NO w300 or w1280
	if len(keys) != 3 {
		t.Errorf("expected 3 uploaded objects (webp+display avif), got %d: %v", len(keys), keys)
	}
	for _, variant := range []string{"original", "w500"} {
		want := result.VariantPaths[variant]
		if !hasKey(keys, want) {
			t.Errorf("missing S3 key %q in %v", want, keys)
		}
	}
	if !hasKey(keys, artworkkey.WebPAVIFSibling(result.VariantPaths["w500"])) {
		t.Errorf("missing AVIF sibling for w500 in %v", keys)
	}
	if hasKey(keys, artworkkey.WebPAVIFSibling(result.VariantPaths["original"])) {
		t.Errorf("unexpected original.avif in %v", keys)
	}
	for _, forbidden := range []string{"w300", "w1280"} {
		if _, ok := result.VariantPaths[forbidden]; ok {
			t.Errorf("logo should not have %s variant", forbidden)
		}
	}
}

func TestCache_ConvertsSVGLogo(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="400" viewBox="0 0 1200 400"><rect width="1200" height="400" fill="#111"/><text x="80" y="255" fill="#fff" font-family="Arial" font-size="180">PRAIRIE</text></svg>`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(svg)
	}))
	t.Cleanup(srv.Close)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/logo.svg",
		ProviderID:  "tmdb",
		ContentType: "series",
		ContentID:   "1396",
		ImageType:   metadata.ImageLogo,
	})
	if err != nil {
		t.Fatalf("Cache SVG logo: %v", err)
	}
	c.WaitAVIFBackfill()
	if result.Thumbhash == "" {
		t.Fatal("Thumbhash is empty")
	}
	if result.BasePath != "tmdb/series/1396/logo" {
		t.Errorf("BasePath = %q, want tmdb/series/1396/logo", result.BasePath)
	}
	// Prairie: original + w500 WebP, plus the w500 AVIF sibling.
	if keys := s3.keys(); len(keys) != 3 {
		t.Errorf("expected 3 uploaded objects, got %d: %v", len(keys), keys)
	}
	for _, variant := range []string{"original", "w500"} {
		want := result.VariantPaths[variant]
		if !hasKey(s3.keys(), want) {
			t.Errorf("missing S3 key %q in %v", want, s3.keys())
		}
	}
}

func TestCache_CapsLargeOriginalVariant(t *testing.T) {
	pngData := makeTestPNG(t, 4200, 900)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	t.Cleanup(srv.Close)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/logo.png",
		ProviderID:  "tmdb",
		ContentType: "series",
		ContentID:   "1396",
		ImageType:   metadata.ImageLogo,
	})
	if err != nil {
		t.Fatalf("Cache large logo: %v", err)
	}
	c.WaitAVIFBackfill()
	original := s3.objectData(result.OriginalPath)
	if len(original) == 0 {
		t.Fatal("missing original.webp upload")
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(original))
	if err != nil {
		t.Fatalf("reading original.webp size: %v", err)
	}
	if cfg.Width != imageutil.MaxCachedOriginalDimension {
		t.Fatalf("original.webp width = %d, want %d", cfg.Width, imageutil.MaxCachedOriginalDimension)
	}
	if len(original) >= 10*1024*1024 {
		t.Fatalf("original.webp size = %d bytes, want < 10 MiB", len(original))
	}
}

func TestCache_LocalizedPosterUsesLanguageScopedPath(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/poster-fr.jpg",
		ProviderID:  "tmdb",
		ContentType: "series",
		ContentID:   "1396",
		ImageType:   metadata.ImagePoster,
		Language:    "fr-CA",
	})
	if err != nil {
		t.Fatalf("Cache localized poster: %v", err)
	}
	c.WaitAVIFBackfill()

	wantBase := "tmdb/series/1396/localizations/fr-ca/poster"
	if result.BasePath != wantBase {
		t.Errorf("BasePath = %q, want %q", result.BasePath, wantBase)
	}
	if !hasKey(s3.keys(), result.OriginalPath) {
		t.Errorf("missing localized original in %v", s3.keys())
	}
}

func TestCache_DownloadError(t *testing.T) {
	srv := startImageServer(t, nil, http.StatusNotFound)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	_, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/missing.jpg",
		ProviderID:  "tmdb",
		ContentType: "movies",
		ContentID:   "999",
		ImageType:   metadata.ImagePoster,
	})
	if err == nil {
		t.Fatal("expected error for 404 response, got nil")
	}
}

func TestCache_RejectsEmptyContentID(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	_, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:   srv.URL + "/poster.jpg",
		ProviderID:  "tmdb",
		ContentType: "series",
		ContentID:   "",
		ImageType:   metadata.ImagePoster,
	})
	if err == nil {
		t.Fatal("expected error for empty content ID, got nil")
	}
	if len(s3.keys()) != 0 {
		t.Fatalf("expected no uploads for empty content ID, got %v", s3.keys())
	}
}

// Season and episode artwork nests under the series. Season 0 is the
// conventional "specials" season and must produce a distinct key, not be
// confused with a missing season dimension (the item-level series poster).
func TestCacheNestsSeriesArtworkKeys(t *testing.T) {
	srv := startImageServer(t, makeTestJPEG(t), http.StatusOK)
	for _, tc := range []struct {
		name            string
		path            string
		imageType       metadata.ImageType
		season, episode *int
		wantBase        string
	}{
		{"season poster", "/season2.jpg", metadata.ImagePoster, new(2), nil, "tmdb/series/1396/seasons/2/poster"},
		{"episode still", "/s02e05.jpg", metadata.ImageStill, new(2), new(5), "tmdb/series/1396/seasons/2/episodes/5/still"},
		{"specials poster", "/specials.jpg", metadata.ImagePoster, new(0), nil, "tmdb/series/1396/seasons/0/poster"},
		{"item-level series poster", "/series-poster.jpg", metadata.ImagePoster, nil, nil, "tmdb/series/1396/poster"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s3 := &mockS3{bucket: "media"}
			c := newWithHTTPClient(s3, srv.Client())
			result, err := c.Cache(context.Background(), CacheRequest{
				SourceURL:     srv.URL + tc.path,
				ProviderID:    "tmdb",
				ContentType:   "series",
				ContentID:     "1396",
				ImageType:     tc.imageType,
				SeasonNumber:  tc.season,
				EpisodeNumber: tc.episode,
			})
			if err != nil {
				t.Fatalf("Cache: %v", err)
			}
			c.WaitAVIFBackfill()
			if result.BasePath != tc.wantBase {
				t.Errorf("BasePath = %q, want %q", result.BasePath, tc.wantBase)
			}
			for _, variant := range []string{"original", "w500", "w300"} {
				want := result.VariantPaths[variant]
				if !hasKey(s3.keys(), want) {
					t.Errorf("missing S3 key %q in %v", want, s3.keys())
				}
			}
		})
	}
}

func TestCache_RejectsEpisodeWithoutSeason(t *testing.T) {
	s3 := &mockS3{bucket: "media"}
	c := New(s3)

	episode := 5
	_, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:     "https://example.com/still.jpg",
		ProviderID:    "tmdb",
		ContentType:   "series",
		ContentID:     "1396",
		ImageType:     metadata.ImageStill,
		EpisodeNumber: &episode,
	})
	if err == nil {
		t.Fatal("expected error for EpisodeNumber without SeasonNumber, got nil")
	}
	if len(s3.keys()) != 0 {
		t.Fatalf("expected no uploads for invalid request, got %v", s3.keys())
	}
}

func TestCache_ResolvesPluginURL(t *testing.T) {
	jpeg := makeTestJPEG(t)
	srv := startImageServer(t, jpeg, http.StatusOK)

	s3 := &mockS3{bucket: "media"}
	c := newWithHTTPClient(s3, srv.Client())

	resolver := stubResolver{httpURL: srv.URL + "/from-resolver.jpg"}
	result, err := c.Cache(context.Background(), CacheRequest{
		SourceURL:     "tmdb://poster/abc.jpg",
		ProviderID:    "tmdb",
		ContentType:   "movies",
		ContentID:     "550",
		ImageType:     metadata.ImagePoster,
		ImageResolver: resolver,
	})
	if err != nil {
		t.Fatalf("Cache plugin URL: %v", err)
	}
	c.WaitAVIFBackfill()
	if result.BasePath != "tmdb/movies/550/poster" {
		t.Errorf("BasePath = %q, want %q", result.BasePath, "tmdb/movies/550/poster")
	}
	if result.Thumbhash == "" {
		t.Error("Thumbhash is empty")
	}
	keys := s3.keys()
	// Prairie's ladder: original plus w500/w300/w200 WebP, with an AVIF
	// sibling for each resized rung (the original has none).
	if len(keys) != 7 {
		t.Errorf("expected 7 uploaded objects, got %d: %v", len(keys), keys)
	}
	for _, variant := range []string{"original", "w500", "w300", "w200"} {
		if want := result.VariantPaths[variant]; !hasKey(keys, want) {
			t.Errorf("missing S3 key %q in %v", want, keys)
		}
	}
	for _, variant := range []string{"w500", "w300", "w200"} {
		if want := artworkkey.WebPAVIFSibling(result.VariantPaths[variant]); !hasKey(keys, want) {
			t.Errorf("missing AVIF sibling %q in %v", want, keys)
		}
	}
}

func TestCacheRetriesTransientPutObjectFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		jpeg := makeTestJPEG(t)

		s3 := &mockS3{bucket: "media", failuresBeforeSuccess: 1}
		c := newWithHTTPClient(s3, nil)

		_, err := c.CacheBytes(context.Background(), jpeg, CacheRequest{
			ProviderID:    "tmdb",
			ContentType:   "series",
			ContentID:     "1396",
			ImageType:     metadata.ImageStill,
			SeasonNumber:  intPointer(1),
			EpisodeNumber: intPointer(1),
		})
		if err != nil {
			t.Fatalf("CacheBytes() error = %v", err)
		}
		if len(s3.keys()) == 0 {
			t.Fatal("expected uploads after retry")
		}
	})
}

func intPointer(v int) *int {
	return &v
}

type stubResolver struct {
	httpURL string
}

func (s stubResolver) ResolveImageURL(_ context.Context, _ string, _ string) string {
	return s.httpURL
}

type countingArtworkStore struct {
	*blobstore.Filesystem
	mu     sync.Mutex
	writes int
}

func (s *countingArtworkStore) Put(ctx context.Context, key string, data []byte) error {
	s.mu.Lock()
	s.writes++
	s.mu.Unlock()
	return s.Filesystem.Put(ctx, key, data)
}

func newWithHTTPClient(s3 ObjectPutter, client *http.Client) *Cacher {
	if client == nil {
		client = http.DefaultClient
	}
	c := &Cacher{s3: s3, httpClient: client}
	c.avifWorkers.Store(int32(avifBackfillConcurrency()))
	return c
}

// The processor's two steps, EncodeImageBytes then StoreEncodedImage, store
// what CacheImageBytes stores, and the encode writes nothing.
func TestEncodeThenStoreMatchesCacheImageBytes(t *testing.T) {
	data := makeTestJPEG(t)
	req := metadata.CacheImageRequest{
		SourceURL:        "file:///library/show/season01/still.jpg",
		ProviderID:       "local",
		ContentType:      "series",
		ContentID:        "1396",
		ImageType:        metadata.ImageStill,
		SeasonNumber:     new(1),
		EpisodeNumber:    new(2),
		Language:         "en",
		KeyDiscriminator: "deadbeef",
	}

	direct := &mockS3{bucket: "artwork"}
	want, err := newWithHTTPClient(direct, nil).CacheImageBytes(context.Background(), data, req)
	if err != nil {
		t.Fatalf("CacheImageBytes: %v", err)
	}

	split := &mockS3{bucket: "artwork"}
	tracker := &recordingRevisionTracker{}
	cacher := newWithHTTPClient(split, nil)
	cacher.SetArtworkRevisionTracker(tracker)
	encoded, err := cacher.EncodeImageBytes(data, req)
	if err != nil {
		t.Fatalf("EncodeImageBytes: %v", err)
	}
	if len(split.keys()) != 0 || len(tracker.recorded()) != 0 {
		t.Fatalf("encode wrote %v and tracked %d revisions, want nothing before the store", split.keys(), len(tracker.recorded()))
	}
	got, err := cacher.StoreEncodedImage(context.Background(), encoded)
	if err != nil {
		t.Fatalf("StoreEncodedImage: %v", err)
	}
	if *got != *want {
		t.Fatalf("encode then store = %+v, want %+v", got, want)
	}
	gotKeys, wantKeys := split.keys(), direct.keys()
	sort.Strings(gotKeys)
	sort.Strings(wantKeys)
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("stored keys = %v, want %v", gotKeys, wantKeys)
	}
	// Prairie tracks the revision once, with the full key list, before upload.
	if len(tracker.recorded()) != 1 {
		t.Fatalf("tracked %d revisions, want 1 before upload", len(tracker.recorded()))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDownloadExcludesBudgetWaitFromNetworkTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		payload := bytes.Repeat([]byte("x"), 2<<20)
		fastClient := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(payload)),
				Body:          io.NopCloser(bytes.NewReader(payload)),
			}, nil
		})}

		// Blocking inside the budget callback longer than downloadTimeout must
		// not fail a healthy response.
		ctx := metadata.WithArtworkByteReservation(t.Context(), func(waitCtx context.Context, _ int64) error {
			timer := time.NewTimer(2 * downloadTimeout)
			defer timer.Stop()
			select {
			case <-timer.C:
				return nil
			case <-waitCtx.Done():
				return waitCtx.Err()
			}
		})
		got, err := downloadWithTimeout(ctx, fastClient, "https://example.test/poster.jpg", false, maxDownloadBytes, downloadTimeout)
		if err != nil {
			t.Fatalf("download paused for budget failed: %v", err)
		}
		if len(got) != len(payload) {
			t.Fatalf("got %d bytes, want %d", len(got), len(payload))
		}

		// A genuinely stalled remote server still hits the network timeout.
		stalledClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}
		if _, err := downloadWithTimeout(t.Context(), stalledClient, "https://example.test/slow.jpg", false, maxDownloadBytes, downloadTimeout); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stalled download error = %v, want context.DeadlineExceeded", err)
		}
	})
}

func (m *mockS3) setExisting(keys ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.existing == nil {
		m.existing = make(map[string]bool)
	}
	for _, key := range keys {
		m.existing[key] = true
	}
}
