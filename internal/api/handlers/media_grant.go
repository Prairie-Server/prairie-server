package handlers

import (
	"context"
	"errors"
	"fmt"

	"github.com/prairie-server/prairie-server/internal/access"
	apimw "github.com/prairie-server/prairie-server/internal/api/middleware"
	"github.com/prairie-server/prairie-server/internal/auth"
	"github.com/prairie-server/prairie-server/internal/catalog"
)

var (
	errMediaGrantUnavailable = errors.New("media grant authority is unavailable")
	errMediaGrantRefused     = errors.New("media grant authority was refused")
)

// mediaGrantAuthority rechecks, on each request, that the account, login
// session and profile a media grant was issued to may still read media.
type mediaGrantAuthority struct {
	Sessions eventsSessionValidator
	Users    access.UserRepository
	Resolver apimw.ViewerResolver
}

type mediaGrantIdentity struct {
	UserID         int
	ProfileID      string
	SessionID      string
	PolicyRevision int64
}

// accessFilter returns the holder's current catalog access. It fails with
// errMediaGrantRefused when the holder has lost the right to use the grant, and
// with errMediaGrantUnavailable when that could not be looked up.
func (a mediaGrantAuthority) accessFilter(ctx context.Context, id mediaGrantIdentity) (catalog.AccessFilter, error) {
	if a.Sessions == nil || a.Users == nil || a.Resolver == nil {
		return catalog.AccessFilter{}, errMediaGrantUnavailable
	}
	authority, valid, err := a.Sessions.ActiveSession(ctx, id.SessionID, id.UserID)
	if err != nil {
		return catalog.AccessFilter{}, fmt.Errorf("%w: checking the session: %w", errMediaGrantUnavailable, err)
	}
	if !valid || (authority.IsRemotePlayback() && id.ProfileID != authority.BoundProfileID) {
		return catalog.AccessFilter{}, errMediaGrantRefused
	}
	user, err := a.Users.GetByID(ctx, id.UserID)
	if err != nil && !auth.IsNotFound(err) {
		return catalog.AccessFilter{}, fmt.Errorf("%w: loading the account: %w", errMediaGrantUnavailable, err)
	}
	if err != nil || user == nil || !user.Enabled || user.AccessPolicyRevision != id.PolicyRevision {
		return catalog.AccessFilter{}, errMediaGrantRefused
	}
	scope, err := a.Resolver.Resolve(ctx, access.ResolveInput{UserID: id.UserID, ProfileID: id.ProfileID, SessionID: id.SessionID, SkipPINVerification: true})
	if err != nil && !auth.IsNotFound(err) && !errors.Is(err, access.ErrProfileNotFound) && !errors.Is(err, access.ErrProfileUnverified) {
		return catalog.AccessFilter{}, fmt.Errorf("%w: resolving the profile: %w", errMediaGrantUnavailable, err)
	}
	if err != nil || !scope.ProfileVerified {
		return catalog.AccessFilter{}, errMediaGrantRefused
	}
	return accessFilterFromScope(scope, id.UserID, id.ProfileID, ""), nil
}
