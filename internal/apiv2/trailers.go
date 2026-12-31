package apiv2

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	catalogpkg "github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/imagesize"
	"github.com/prairie-server/prairie-server/internal/trailers"
)

const (
	trailerPathKey  = "site_key"
	trailerFilePath = Prefix + "/catalog/items/{id}/videos/{" + trailerPathKey + "}/file"
)

// TrailerService authorizes and opens trailers this server has downloaded.
type TrailerService interface {
	Authorize(ctx context.Context, identity trailers.Identity, contentID, siteKey string, filter catalogpkg.AccessFilter, accessExpiry time.Time) (string, time.Time, error)
	OpenGrant(ctx context.Context, contentID, siteKey, token string) (trailers.Download, *os.File, os.FileInfo, error)
}

type TrailerPlaybackInput struct {
	ContentID string `path:"id"`
	SiteKey   string `path:"site_key" maxLength:"64" doc:"The video's site_key from the title's videos"`
}

type TrailerPlayback struct {
	URL         string    `json:"url" format:"uri-reference" doc:"Short-lived credential, relative to this server; do not log, persist, or share"`
	ExpiresAt   time.Time `json:"expires_at"`
	ContentType string    `json:"content_type" example:"video/mp4"`
}

type TrailerPlaybackOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         TrailerPlayback
}

func registerTrailers(reg *Registry) {
	op := Operation{Operation: humaOp(http.MethodPost, Prefix+"/catalog/items/{id}/videos/{site_key}/playback", "createTrailerPlayback", "catalog", "Authorize this account and profile to play the server's own copy of a trailer, for a video marked downloaded."), Class: ClassProfileScoped, ServiceBacked: true, RetrySafety: RetrySafetyNaturalIdempotent}
	Register(reg, withOrigins(op, grantedPlayback), func(ctx context.Context, in *TrailerPlaybackInput) (*TrailerPlaybackOutput, error) {
		if reg.deps.Trailers == nil || reg.deps.CatalogAccess == nil {
			return nil, unavailable("trailer downloads")
		}
		if !capabilityLoginAllowed(ctx) {
			return nil, NewProblem(TypeAuthenticationRequired, "A current login session is required.")
		}
		viewer, p := reg.itemViewer(ctx, imagesize.Request{}, "", "")
		if p != nil {
			return nil, p
		}
		claims := claimsFrom(ctx)
		scope, _ := scopeFrom(ctx)
		identity := trailers.Identity{UserID: claims.UserID, ProfileID: viewer.ProfileID, SessionID: claims.SessionID, PolicyRevision: scope.PolicyRevision}
		token, expires, err := reg.deps.Trailers.Authorize(ctx, identity, in.ContentID, in.SiteKey, viewer.Access, claims.ExpiresAt.Time)
		if err != nil {
			return nil, trailerProblem(err)
		}
		location := Prefix + "/catalog/items/" + url.PathEscape(in.ContentID) + "/videos/" + url.PathEscape(in.SiteKey) + "/file?token=" + url.QueryEscape(token)
		return &TrailerPlaybackOutput{CacheControl: playbackCacheControl, Body: TrailerPlayback{URL: location, ExpiresAt: expires, ContentType: trailers.ContentType}}, nil
	})
	registerTrailerFile(reg, http.MethodGet, "getTrailerFile")
	registerTrailerFile(reg, http.MethodHead, "headTrailerFile")
}

func registerTrailerFile(reg *Registry, method, operationID string) {
	text := func() *huma.Schema { return &huma.Schema{Type: huma.TypeString} }
	params := []*huma.Param{
		{Name: "id", In: paramInPath, Required: true, Schema: text()},
		{Name: trailerPathKey, In: paramInPath, Required: true, Schema: text()},
		{Name: directAccountToken, In: directParamQuery, Required: true, Schema: text(), Description: "Short-lived trailer playback grant"},
	}
	for _, name := range []string{directRangeHeader, directIfRange, ifMatchField, ifNoneMatchField, directIfModified, directIfUnmodified} {
		params = append(params, &huma.Param{Name: name, In: paramInHeader, Schema: text()})
	}
	var content map[string]*huma.MediaType
	if method == http.MethodGet {
		content = map[string]*huma.MediaType{}
		for _, mime := range []string{trailers.ContentType, directMultipart} {
			content[mime] = &huma.MediaType{Schema: &huma.Schema{Type: huma.TypeString, Format: directBinaryFormat}}
		}
	}
	headers := map[string]*huma.Param{}
	for _, name := range []string{directContentType, directContentLength, directContentRange, directAcceptRanges, etagField, directLastModified, directCacheControl} {
		headers[name] = &huma.Param{Schema: text()}
	}
	responses := map[string]*huma.Response{
		"200": {Description: "The trailer", Content: content, Headers: headers},
		"206": {Description: themeRangeDescription, Content: content, Headers: headers},
		"304": {Description: "Trailer unchanged"},
	}
	for _, status := range []int{400, 401, 404, 412, 416, 500, 503} {
		responses[strconv.Itoa(status)] = &huma.Response{Description: http.StatusText(status), Content: map[string]*huma.MediaType{problemContentType: {Schema: reg.api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "")}}}
	}
	raw := RawOperation{
		Operation: Operation{
			Operation: huma.Operation{Method: method, Path: trailerFilePath, OperationID: operationID, Tags: []string{"catalog"}, Parameters: params, Responses: responses},
			Class:     ClassPublic, ServiceBacked: true, Untimed: true,
		},
		Protocol: "trailer-file",
		Reason:   "A scoped playback grant and current access checks authorize a downloaded trailer, served with range and conditional HTTP semantics.",
	}
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reg.deps.Trailers == nil {
			writeProblem(w, r, unavailable("trailer downloads"))
			return
		}
		d, f, info, err := reg.deps.Trailers.OpenGrant(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, trailerPathKey), r.URL.Query().Get(directAccountToken))
		if err != nil {
			writeProblem(w, r, trailerProblem(err))
			return
		}
		defer func() { _ = f.Close() }()
		trailers.Serve(&directDownloadWriter{ResponseWriter: w, request: r}, r, d, f, info)
	})
	if reg.deps.ObserveDownloadDelivery != nil {
		handler = reg.deps.ObserveDownloadDelivery(method, trailerFilePath, handler)
	}
	RegisterRaw(reg, raw, handler)
}

func trailerProblem(err error) *Problem {
	switch {
	case errors.Is(err, trailers.ErrNotFound), errors.Is(err, catalogpkg.ErrItemNotFound):
		return NewProblem(TypeNotFound, "Trailer not found.")
	case errors.Is(err, trailers.ErrGrant):
		return NewProblem(TypeAuthenticationRequired, "The trailer playback grant is invalid or expired.")
	case errors.Is(err, trailers.ErrUnavailable):
		return unavailable("trailer downloads")
	default:
		return NewProblem(TypeInternalError, "The trailer could not be opened.")
	}
}
