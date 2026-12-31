// Package trailers keeps copies of library titles' trailers on this server and
// serves them. Downloading is off unless an administrator turns it on.
package trailers

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	// Dir is Prairie's own storage for trailers. It is never a library folder,
	// so scans do not see it. API servers must share it to share the files.
	Dir = "/var/lib/prairie/trailers"

	SettingEnabled = "trailers.download_enabled"
	SettingLimitGB = "trailers.storage_limit_gb"

	// SiteYouTube is the only site trailers are downloaded from.
	SiteYouTube = "youtube"

	ContentType = "video/mp4"

	defaultLimitGB = 50
	bytesPerGB     = int64(1) << 30
	// maxFileBytes bounds one trailer. A pass stops while this much is still
	// free under the limit, so the last download cannot cross it.
	maxFileBytes = int64(200) << 20
)

var (
	ErrNotFound    = errors.New("downloaded trailer not found")
	ErrUnavailable = errors.New("downloaded trailer is unavailable on this server")
	ErrGrant       = errors.New("invalid trailer playback grant")
	// ErrNotInstalled means this server has no yt-dlp.
	ErrNotInstalled = errors.New("yt-dlp is not installed")
	// ErrVideo means the video itself cannot be downloaded, whatever the server
	// does.
	ErrVideo = errors.New("the video cannot be downloaded")
)

// youTubeKey matches a YouTube video id. Keys come from metadata providers and
// end up in a command line, a URL and a file name, so nothing else is accepted.
var youTubeKey = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ValidKey reports whether key is a YouTube video id.
func ValidKey(key string) bool { return youTubeKey.MatchString(key) }

// Download is one trailer stored on this server.
type Download struct {
	SiteKey  string
	FileName string
	// FolderID names the folder the file is in, see folderIDFile.
	FolderID     string
	Size         int64
	DownloadedAt time.Time
}

// Candidate is a trailer to download for a title that has none stored.
type Candidate struct {
	SiteKey string
	// Attempts counts the downloads of this trailer that failed in a row.
	Attempts int
}

// Open opens a stored trailer, confined to dir, and refuses a file that is not
// the one that was downloaded.
func Open(dir string, d Download) (*os.File, os.FileInfo, error) {
	if !filepath.IsLocal(d.FileName) {
		return nil, nil, ErrUnavailable
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(d.FileName)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != d.Size {
		_ = f.Close()
		return nil, nil, ErrUnavailable
	}
	return f, info, nil
}
