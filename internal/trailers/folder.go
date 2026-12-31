package trailers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// folderIDFile names the trailer folder. Each record carries the id of the
	// folder its file is in, so a server that sees another folder, or an empty
	// mount point, does not take those files for deleted. An administrator who
	// means to start over in a new folder puts an empty file of this name there.
	folderIDFile = ".prairie-trailers-id"

	// The prefix sets files this package wrote apart from anyone else's.
	filePrefix = "prairie-trailer-"
	fileSuffix = ".mp4"
)

// ErrWrongFolder means the recorded trailers are in a folder other than the one
// this server sees.
var ErrWrongFolder = errors.New("the trailer folder is not the one the downloaded trailers are in")

func fileName(siteKey string) string { return filePrefix + siteKey + fileSuffix }

// ourFile reports whether name is one fileName returns.
func ourFile(name string) bool {
	key, prefixed := strings.CutPrefix(name, filePrefix)
	key, suffixed := strings.CutSuffix(key, fileSuffix)
	return prefixed && suffixed && ValidKey(key)
}

// claimFolder returns the id of the trailer folder and the trailers recorded in
// it, or ErrWrongFolder. When nothing is recorded, a folder without an id gets
// one if create is set, and otherwise the id is empty.
func (s *Service) claimFolder(ctx context.Context, create bool) (string, []Download, error) {
	ready, err := s.Store.Ready(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("listing downloaded trailers: %w", err)
	}
	content, err := os.ReadFile(filepath.Join(s.Dir, folderIDFile))
	if errors.Is(err, os.ErrNotExist) {
		if len(ready) > 0 {
			return "", nil, ErrWrongFolder
		}
		if !create {
			return "", nil, nil
		}
		id, err := s.nameFolder()
		return id, nil, err
	}
	if err != nil {
		return "", nil, fmt.Errorf("reading the trailer folder's id: %w", err)
	}
	id := strings.TrimSpace(string(content))
	if id == "" {
		for _, download := range ready {
			if err := s.Store.Delete(ctx, download.SiteKey); err != nil {
				return "", nil, fmt.Errorf("forgetting a trailer in another folder: %w", err)
			}
		}
		id, err := s.nameFolder()
		return id, nil, err
	}
	for _, download := range ready {
		if download.FolderID != id {
			return "", nil, ErrWrongFolder
		}
	}
	return id, ready, nil
}

// nameFolder writes a new id. It is moved into place, since an empty file means
// something else.
func (s *Service) nameFolder() (string, error) {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return "", fmt.Errorf("creating the trailer folder: %w", err)
	}
	id := rand.Text()
	path := filepath.Join(s.Dir, folderIDFile)
	if err := os.WriteFile(path+".new", []byte(id+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("writing the trailer folder's id: %w", err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		return "", fmt.Errorf("writing the trailer folder's id: %w", err)
	}
	return id, nil
}
