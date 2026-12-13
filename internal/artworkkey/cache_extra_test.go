package artworkkey

import (
	"strings"
	"testing"
	"time"
)

func TestWindowGrace(t *testing.T) {
	if got := WindowGrace(time.Minute, time.Hour*100); got != time.Hour*100 {
		t.Errorf("other window grace = %v, want unchanged", got)
	}
	if got, want := WindowGrace(Window, ReplacedRetention*2), ReplacedRetention-Window; got != want {
		t.Errorf("window grace = %v, want cut to %v", got, want)
	}
	if got := WindowGrace(Window, time.Second); got != time.Second {
		t.Errorf("small grace = %v, want unchanged", got)
	}
}

func TestLibraryPosterKeyFor(t *testing.T) {
	key := LibraryPosterKeyFor(7, []byte("poster"), ".webp")
	if !strings.HasPrefix(key, LibraryPosterPrefix+"7/"+ImagePoster+"/original.") || !strings.HasSuffix(key, ".webp") {
		t.Errorf("key = %q", key)
	}
	if again := LibraryPosterKeyFor(7, []byte("poster"), ".webp"); again != key {
		t.Errorf("key not deterministic: %q vs %q", again, key)
	}
	if other := LibraryPosterKeyFor(7, []byte("other"), ".webp"); other == key {
		t.Errorf("different bytes gave the same key %q", key)
	}
}

func TestChapterImageKeyRejects(t *testing.T) {
	h := strings.Repeat("a", 64)
	for _, key := range []string{
		"other/1/0/w300.webp",
		"chapter-images/1/0",
		"chapter-images/x/0/w300.webp",
		"chapter-images/01/0/w300.webp",
		"chapter-images/1/zz/w300.webp",
		"chapter-images/1/0/w300.png",
		"chapter-images/1/0/300.webp",
		"chapter-images/1/0/w03.webp",
		"chapter-images/1/marker-" + h + "/w300.webp",
		"chapter-images/1/marker-" + h + "-bad/w300.webp",
		"chapter-images/1/0-bad/w300.webp",
		"chapter-images/99999999999999999999/0/w300.webp",
	} {
		if _, _, ok := ChapterImageKey(key); ok {
			t.Errorf("ChapterImageKey(%q) ok, want false", key)
		}
	}
	for key, wantDigest := range map[string]bool{
		"chapter-images/1/0/w300.webp":                          false,
		"chapter-images/1/2-" + h + "/w300.webp":                true,
		"chapter-images/1/marker-" + h + "-" + h + "/w300.webp": true,
	} {
		id, digest, ok := ChapterImageKey(key)
		if !ok || id != 1 || digest != wantDigest {
			t.Errorf("ChapterImageKey(%q) = %d, %v, %v", key, id, digest, ok)
		}
	}
}

func TestIsTrickplaySheetKeyRejects(t *testing.T) {
	for _, key := range []string{
		"other/1/2/0.2.jpg",
		"trickplay/1/2",
		"trickplay/x/2/0.2.jpg",
		"trickplay/1/x/0.2.jpg",
		"trickplay/1/2/0.2.png",
		"trickplay/1/2/0.3.jpg",
		"trickplay/1/2/x.2.jpg",
		"trickplay/1/2/02",
	} {
		if IsTrickplaySheetKey(key) {
			t.Errorf("IsTrickplaySheetKey(%q) = true, want false", key)
		}
	}
	if !IsTrickplaySheetKey("trickplay/1/2/0.2.jpg") {
		t.Error("valid trickplay key rejected")
	}
}

func TestIsCatalogKeyRejects(t *testing.T) {
	h := strings.Repeat("b", 64)
	for _, key := range []string{
		"a/b/c/d",
		"tmdb/movies//poster/w500." + h + ".webp",
		"tmdb/movies/1/nothing/w500." + h + ".webp",
		"tmdb/movies/1/poster/w500.nothex.webp",
		"tmdb/movies/1/poster/w500." + h + ".WEBP",
		"tmdb/movies/1/poster/w500." + h,
		"tmdb/movies/1/poster/w9999." + h + ".webp",
	} {
		if isCatalogKey(key) {
			t.Errorf("isCatalogKey(%q) = true, want false", key)
		}
	}
	if isExtension(".") || isExtension(".a-b") || !isExtension(".webp") {
		t.Error("isExtension misjudged")
	}
}
