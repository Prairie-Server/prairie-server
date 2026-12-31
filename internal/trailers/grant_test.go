package trailers

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var testIdentity = Identity{UserID: 7, ProfileID: "p", SessionID: "s", PolicyRevision: 3}

func TestGrantOpensOnlyItsTrailer(t *testing.T) {
	signer := NewSigner("secret")
	d := Download{SiteKey: key(1), Size: 5}
	token, expires, err := signer.Mint(testIdentity, "movie", d, time.Time{})
	if err != nil || time.Until(expires) > GrantLifetime {
		t.Fatalf("expires = %v, err = %v", expires, err)
	}
	grant, err := signer.Validate(token, "movie", d.SiteKey)
	if err != nil || grant.Identity != testIdentity || grant.Size != 5 {
		t.Fatalf("grant = %+v, err = %v", grant, err)
	}
	refused := map[string]struct {
		signer            *Signer
		token, item, site string
	}{
		"other item":    {signer, token, "other", d.SiteKey},
		"other trailer": {signer, token, "movie", key(2)},
		"other secret":  {NewSigner("different"), token, "movie", d.SiteKey},
		"no secret":     {NewSigner(""), token, "movie", d.SiteKey},
		"no token":      {signer, "", "movie", d.SiteKey},
	}
	for name, tc := range refused {
		if _, err := tc.signer.Validate(tc.token, tc.item, tc.site); !errors.Is(err, ErrGrant) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestGrantEndsWithTheSession(t *testing.T) {
	signer := NewSigner("secret")
	d := Download{SiteKey: key(1), Size: 5}
	end := time.Now().Add(time.Minute)
	if _, expires, err := signer.Mint(testIdentity, "movie", d, end); err != nil || !expires.Equal(end) {
		t.Fatalf("expires = %v, err = %v", expires, err)
	}
	if _, _, err := signer.Mint(testIdentity, "movie", d, time.Now().Add(-time.Minute)); !errors.Is(err, ErrGrant) {
		t.Fatalf("ended session: err = %v", err)
	}
	if _, _, err := signer.Mint(Identity{UserID: 7, ProfileID: "p"}, "movie", d, time.Time{}); !errors.Is(err, ErrGrant) {
		t.Fatalf("no session: err = %v", err)
	}
}

func TestOpenAndServe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := Download{SiteKey: key(1), FileName: "a.mp4", Size: 5}
	f, info, err := Open(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Range", "bytes=1-3")
	w := httptest.NewRecorder()
	Serve(w, r, d, f, info)
	body, _ := io.ReadAll(w.Body)
	if w.Code != http.StatusPartialContent || string(body) != "ide" || w.Header().Get("Content-Type") != ContentType {
		t.Fatalf("code = %d, body = %q, headers = %v", w.Code, body, w.Header())
	}

	for name, bad := range map[string]Download{
		"gone":    {FileName: "b.mp4", Size: 5},
		"changed": {FileName: "a.mp4", Size: 6},
		"outside": {FileName: "../" + filepath.Base(dir) + "/a.mp4", Size: 5},
	} {
		if f, _, err := Open(dir, bad); err == nil {
			_ = f.Close()
			t.Errorf("%s: opened", name)
		}
	}
}
