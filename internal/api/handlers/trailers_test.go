package handlers

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/access"
	"github.com/prairie-server/prairie-server/internal/auth"
	"github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/trailers"
)

const trailerTestKey = "abcdefghijk"

type trailerStoreFixture struct {
	download  trailers.Download
	storeErr  error
	accessErr error
	filter    catalog.AccessFilter
}

func (s *trailerStoreFixture) ForItem(_ context.Context, contentID, siteKey string) (trailers.Download, error) {
	if contentID != "movie" || siteKey != s.download.SiteKey {
		return trailers.Download{}, trailers.ErrNotFound
	}
	return s.download, s.storeErr
}

func (s *trailerStoreFixture) EnsureAccessible(_ context.Context, _ string, filter catalog.AccessFilter) error {
	s.filter = filter
	return s.accessErr
}

func TestTrailerGrantRechecksCurrentAuthorityAndFile(t *testing.T) {
	dir := t.TempDir()
	const body = "trailer bytes"
	name := trailerTestKey + ".mp4"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &trailerStoreFixture{download: trailers.Download{SiteKey: trailerTestKey, FileName: name, Size: int64(len(body))}}
	users := &socketUserFixture{user: models.User{ID: 7, Enabled: true, AccessPolicyRevision: 2}}
	sessions := &socketSessionFixture{valid: true, account: users}
	viewer := &socketViewerFixture{scope: access.Scope{UserID: 7, ProfileID: "profile", ProfileVerified: true, AllowedLibraryIDs: []int{3}}}
	h := &TrailersHandler{Signer: trailers.NewSigner("test secret"), Store: store, Items: store, Dir: dir, Sessions: sessions, Users: users, Resolver: viewer}
	identity := trailers.Identity{UserID: 7, ProfileID: "profile", SessionID: "session", PolicyRevision: 2}
	authorize := func() (string, error) {
		token, _, err := h.Authorize(t.Context(), identity, "movie", trailerTestKey, catalog.AccessFilter{}, time.Now().Add(time.Minute))
		return token, err
	}
	token, err := authorize()
	if err != nil {
		t.Fatal(err)
	}
	_, f, _, err := h.OpenGrant(t.Context(), "movie", trailerTestKey, token)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || string(got) != body {
		t.Fatalf("opened trailer = %q, %v", got, err)
	}
	if len(store.filter.AllowedLibraryIDs) != 1 || store.filter.AllowedLibraryIDs[0] != 3 {
		t.Fatalf("current scope was not applied: %+v", store.filter)
	}

	for _, tc := range []struct {
		name          string
		change, reset func()
		want          error
	}{
		{"logout", func() { sessions.valid = false }, func() { sessions.valid = true }, trailers.ErrGrant},
		{"disabled account", func() { users.user.Enabled = false }, func() { users.user.Enabled = true }, trailers.ErrGrant},
		{"policy revision", func() { users.user.AccessPolicyRevision++ }, func() { users.user.AccessPolicyRevision-- }, trailers.ErrGrant},
		{"deleted profile", func() { viewer.err = access.ErrProfileNotFound }, func() { viewer.err = nil }, trailers.ErrGrant},
		{"revoked library", func() { store.accessErr = catalog.ErrItemNotFound }, func() { store.accessErr = nil }, catalog.ErrItemNotFound},
		{"removed trailer", func() { store.storeErr = trailers.ErrNotFound }, func() { store.storeErr = nil }, trailers.ErrNotFound},
		{"replaced trailer", func() { store.download.Size++ }, func() { store.download.Size-- }, trailers.ErrGrant},
		{"account lookup fails", func() { users.err = errors.New("database is down") }, func() { users.err = nil }, trailers.ErrUnavailable},
		{"account is gone", func() { users.err = auth.ErrNotFound }, func() { users.err = nil }, trailers.ErrGrant},
		{"profile lookup fails", func() { viewer.err = errors.New("database is down") }, func() { viewer.err = nil }, trailers.ErrUnavailable},
		{"no session store", func() { h.Sessions = nil }, func() { h.Sessions = sessions }, trailers.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change()
			defer tc.reset()
			_, f, _, err := h.OpenGrant(t.Context(), "movie", trailerTestKey, token)
			if f != nil {
				_ = f.Close()
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("OpenGrant error = %v, want %v", err, tc.want)
			}
		})
	}

	if _, _, _, err := h.OpenGrant(t.Context(), "other", trailerTestKey, token); !errors.Is(err, trailers.ErrGrant) {
		t.Fatalf("grant for another title: %v", err)
	}
	store.accessErr = catalog.ErrItemNotFound
	if _, err := authorize(); !errors.Is(err, catalog.ErrItemNotFound) {
		t.Fatalf("authorize without access: %v", err)
	}
	store.accessErr = nil
	h.Dir = t.TempDir()
	if _, err := authorize(); err == nil {
		t.Fatal("authorized a trailer this node does not have")
	}
}
