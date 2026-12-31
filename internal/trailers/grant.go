package trailers

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/prairie-server/prairie-server/internal/httpstream"
)

const (
	// GrantLifetime is how long a playback URL works. A player asks for more of
	// the file as it plays, so this covers a long trailer with pauses.
	GrantLifetime = 30 * time.Minute

	grantAudience = "trailer-file"
)

// Identity is the account, profile and login session a grant was issued to.
type Identity struct {
	UserID         int    `json:"user_id"`
	ProfileID      string `json:"profile_id"`
	SessionID      string `json:"session_id"`
	PolicyRevision int64  `json:"policy_revision"`
}

// Grant lets its holder read one trailer of one item, and nothing else.
type Grant struct {
	Identity
	ContentID string `json:"content_id"`
	SiteKey   string `json:"site_key"`
	Size      int64  `json:"size"`
	jwt.RegisteredClaims
}

// Signer issues and checks playback grants.
type Signer struct{ key []byte }

func NewSigner(secret string) *Signer {
	if secret == "" {
		return &Signer{}
	}
	digest := sha256.Sum256([]byte("prairie.trailer-file.v1\x00" + secret))
	return &Signer{key: digest[:]}
}

// Mint signs a grant that ends with the login session if that ends first.
func (s *Signer) Mint(identity Identity, contentID string, d Download, sessionExpiry time.Time) (string, time.Time, error) {
	if len(s.key) == 0 || identity.UserID <= 0 || identity.ProfileID == "" || identity.SessionID == "" || contentID == "" || d.SiteKey == "" {
		return "", time.Time{}, ErrGrant
	}
	now := time.Now()
	expires := now.Add(GrantLifetime)
	if !sessionExpiry.IsZero() && sessionExpiry.Before(expires) {
		expires = sessionExpiry
	}
	if !expires.After(now) {
		return "", time.Time{}, ErrGrant
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Grant{
		Identity: identity, ContentID: contentID, SiteKey: d.SiteKey, Size: d.Size,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{grantAudience}, ExpiresAt: jwt.NewNumericDate(expires), IssuedAt: jwt.NewNumericDate(now),
		},
	}).SignedString(s.key)
	return token, expires, err
}

// Validate checks a grant against the item and trailer the request names.
func (s *Signer) Validate(token, contentID, siteKey string) (*Grant, error) {
	if len(s.key) == 0 || token == "" {
		return nil, ErrGrant
	}
	var grant Grant
	parsed, err := jwt.ParseWithClaims(token, &grant, func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithAudience(grantAudience))
	if err != nil || !parsed.Valid || grant.ContentID != contentID || grant.SiteKey != siteKey ||
		grant.UserID <= 0 || grant.ProfileID == "" || grant.SessionID == "" {
		return nil, ErrGrant
	}
	return &grant, nil
}

// Serve writes an opened trailer with range and conditional request support.
func Serve(w http.ResponseWriter, r *http.Request, d Download, f *os.File, info os.FileInfo) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", ContentType)
	w.Header().Set("ETag", fmt.Sprintf(`"trailer-%s-%d-%d"`, d.SiteKey, d.Size, info.ModTime().UnixNano()))
	http.ServeContent(httpstream.NewRollingDeadlineWriter(w), r, "", info.ModTime(), f)
}
