package handlers

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/prairie-server/prairie-server/internal/access"
	apimw "github.com/prairie-server/prairie-server/internal/api/middleware"
	"github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/playback"
	"github.com/prairie-server/prairie-server/internal/streamtelemetry"
	"github.com/prairie-server/prairie-server/internal/trailers"
)

type trailerFinder interface {
	ForItem(ctx context.Context, contentID, siteKey string) (trailers.Download, error)
}

type downloadedTrailerAccess interface {
	EnsureAccessible(ctx context.Context, contentID string, filter catalog.AccessFilter) error
}

// TrailersHandler authorizes playback of downloaded trailers. A grant covers
// one trailer of one title, and current access is checked again on each read.
type TrailersHandler struct {
	Signer   *trailers.Signer
	Store    trailerFinder
	Items    downloadedTrailerAccess
	Dir      string
	Sessions eventsSessionValidator
	Users    access.UserRepository
	Resolver apimw.ViewerResolver
}

// Authorize returns a short-lived grant for a trailer the viewer may play. It
// opens the file first, so a node without the trailer folder refuses here and
// the client can stream the trailer from its site instead.
func (h *TrailersHandler) Authorize(ctx context.Context, identity trailers.Identity, contentID, siteKey string, filter catalog.AccessFilter, accessExpiry time.Time) (string, time.Time, error) {
	d, err := h.find(ctx, contentID, siteKey, filter)
	if err != nil {
		return "", time.Time{}, err
	}
	f, _, err := trailers.Open(h.Dir, d)
	if err != nil {
		return "", time.Time{}, err
	}
	_ = f.Close()
	return h.Signer.Mint(identity, contentID, d, accessExpiry)
}

// OpenGrant checks a grant against its holder's current access and opens the
// trailer. The caller closes the file.
func (h *TrailersHandler) OpenGrant(ctx context.Context, contentID, siteKey, token string) (trailers.Download, *os.File, os.FileInfo, error) {
	grant, err := h.Signer.Validate(token, contentID, siteKey)
	if err != nil {
		return trailers.Download{}, nil, nil, err
	}
	filter, err := mediaGrantAuthority{Sessions: h.Sessions, Users: h.Users, Resolver: h.Resolver}.accessFilter(ctx, mediaGrantIdentity{
		UserID: grant.UserID, ProfileID: grant.ProfileID, SessionID: grant.SessionID, PolicyRevision: grant.PolicyRevision,
	})
	if errors.Is(err, errMediaGrantUnavailable) {
		return trailers.Download{}, nil, nil, trailers.ErrUnavailable
	}
	if err != nil {
		return trailers.Download{}, nil, nil, trailers.ErrGrant
	}
	d, err := h.find(ctx, contentID, siteKey, filter)
	if err != nil {
		return trailers.Download{}, nil, nil, err
	}
	if d.Size != grant.Size {
		return trailers.Download{}, nil, nil, trailers.ErrGrant
	}
	streamtelemetry.Attach(ctx, streamtelemetry.Attachment{Subject: streamtelemetry.UserSubject(grant.UserID), ProfileID: grant.ProfileID, PlayMethod: string(playback.PlayDirect)})
	f, info, err := trailers.Open(h.Dir, d)
	if err != nil {
		return trailers.Download{}, nil, nil, err
	}
	return d, f, info, nil
}

func (h *TrailersHandler) find(ctx context.Context, contentID, siteKey string, filter catalog.AccessFilter) (trailers.Download, error) {
	if err := h.Items.EnsureAccessible(ctx, contentID, filter); err != nil {
		return trailers.Download{}, err
	}
	return h.Store.ForItem(ctx, contentID, siteKey)
}
