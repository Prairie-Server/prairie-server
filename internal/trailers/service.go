package trailers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// passLimit caps one pass, to stay polite to YouTube.
	passLimit = 50
	// stopAfter failures in a row, YouTube is refusing this server rather than
	// individual videos being gone.
	stopAfter = 5

	partialPrefix = ".partial-"
	saveTimeout   = 10 * time.Second
	day           = 24 * time.Hour
)

// Settings reads a server setting.
type Settings interface {
	Get(ctx context.Context, key string) (string, error)
}

// Store records what has been downloaded.
type Store interface {
	Candidates(ctx context.Context, now time.Time, limit int) ([]Candidate, error)
	Ready(ctx context.Context) ([]Download, error)
	Unused(ctx context.Context) ([]Download, error)
	MarkReady(ctx context.Context, d Download) error
	// MarkFailed sets how often in a row the trailer has failed and when it is
	// tried again.
	MarkFailed(ctx context.Context, siteKey, message string, attempts int, next time.Time) error
	Delete(ctx context.Context, siteKey string) error
}

// Fetcher downloads one trailer into dir.
type Fetcher interface {
	Available() bool
	Fetch(ctx context.Context, siteKey, dir string) (string, error)
}

// Result describes one pass.
type Result struct {
	Disabled   bool `json:"disabled,omitempty"`
	Downloaded int  `json:"downloaded"`
	Failed     int  `json:"failed"`
	Removed    int  `json:"removed"`
	// Full means the storage limit ended the pass.
	Full bool `json:"full,omitempty"`
	// Stopped means failures in a row ended the pass.
	Stopped bool `json:"stopped,omitempty"`
}

// Service downloads missing trailers and keeps the folder within its limit.
// The caller makes sure one pass runs at a time across all servers.
type Service struct {
	Store    Store
	Settings Settings
	Fetcher  Fetcher
	Dir      string
	Now      func() time.Time
}

// Run tidies the folder and then, when downloading is on, fetches trailers for
// titles that have none. Tidying also runs when downloading is off, so trailers
// of removed titles do not stay behind.
func (s *Service) Run(ctx context.Context, progress func(done, total int)) (Result, error) {
	var result Result
	enabled, err := s.Settings.Get(ctx, SettingEnabled)
	if err != nil {
		return result, fmt.Errorf("reading %s: %w", SettingEnabled, err)
	}
	result.Disabled = enabled != "true"
	limit, err := s.limit(ctx)
	if err != nil {
		return result, err
	}
	available := s.Fetcher.Available()
	folderID, used, err := s.tidy(ctx, limit, !result.Disabled && available, &result)
	if err != nil || result.Disabled {
		return result, err
	}
	if !available {
		return result, ErrNotInstalled
	}
	candidates, err := s.Store.Candidates(ctx, s.Now(), passLimit)
	if err != nil {
		return result, fmt.Errorf("finding titles without a trailer: %w", err)
	}
	var streak []failure
	for i, candidate := range candidates {
		progress(i, len(candidates))
		if used+maxFileBytes > limit {
			result.Full = true
			break
		}
		download, err := s.fetch(ctx, candidate.SiteKey, folderID)
		if ctx.Err() != nil {
			// Being stopped says nothing about the trailer.
			return result, ctx.Err()
		}
		if err != nil {
			slog.WarnContext(ctx, "trailer download failed", "component", "trailers", "site_key", candidate.SiteKey, "error", err)
			result.Failed++
			if errors.Is(err, ErrVideo) {
				// This says nothing about the server, so it is no part of a streak.
				if err := s.recordFailures(ctx, []failure{{candidate, err}}, false); err != nil {
					return result, err
				}
				continue
			}
			streak = append(streak, failure{candidate, err})
			if len(streak) >= stopAfter {
				result.Stopped = true
				break
			}
			continue
		}
		used += download.Size
		result.Downloaded++
		if err := s.recordFailures(ctx, streak, false); err != nil {
			return result, err
		}
		streak = nil
	}
	return result, s.recordFailures(ctx, streak, result.Stopped)
}

type failure struct {
	candidate Candidate
	err       error
}

// recordFailures makes failed trailers wait. When the server was refused, the
// failures say nothing about the trailers: they do not count against them, and
// the wait is only so that others get their turn in the next pass.
func (s *Service) recordFailures(ctx context.Context, failures []failure, refused bool) error {
	for _, f := range failures {
		attempts, wait := f.candidate.Attempts+1, retryAfter(f.candidate.Attempts)
		if refused {
			attempts, wait = f.candidate.Attempts, day
		}
		if err := s.Store.MarkFailed(ctx, f.candidate.SiteKey, f.err.Error(), attempts, s.Now().Add(wait)); err != nil {
			return fmt.Errorf("recording a failed trailer download: %w", err)
		}
	}
	return nil
}

// fetch downloads into a folder of its own and moves the finished file into
// place, so a file under its final name is always complete.
func (s *Service) fetch(ctx context.Context, siteKey, folderID string) (Download, error) {
	if !ValidKey(siteKey) {
		return Download{}, fmt.Errorf("%w: not a YouTube video id", ErrVideo)
	}
	partial, err := os.MkdirTemp(s.Dir, partialPrefix)
	if err != nil {
		return Download{}, err
	}
	defer func() { _ = os.RemoveAll(partial) }()
	path, err := s.Fetcher.Fetch(ctx, siteKey, partial)
	if err != nil {
		return Download{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Download{}, err
	}
	if info.Size() == 0 || info.Size() > maxFileBytes {
		return Download{}, fmt.Errorf("downloaded trailer has an unusable size of %d bytes", info.Size())
	}
	download := Download{SiteKey: siteKey, FileName: fileName(siteKey), FolderID: folderID, Size: info.Size(), DownloadedAt: s.Now()}
	target := filepath.Join(s.Dir, download.FileName)
	if err := os.Rename(path, target); err != nil {
		return Download{}, err
	}
	// A stop at this point must not lose the row, or the next pass deletes the
	// file.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	if err := s.Store.MarkReady(saveCtx, download); err != nil {
		_ = os.Remove(target)
		return Download{}, fmt.Errorf("recording a downloaded trailer: %w", err)
	}
	return download, nil
}

// tidy brings the folder and the records in line and returns the folder's id
// and the bytes in use. It only deletes files this package wrote.
func (s *Service) tidy(ctx context.Context, limit int64, create bool, result *Result) (string, int64, error) {
	folderID, ready, err := s.claimFolder(ctx, create)
	if err != nil || folderID == "" {
		return "", 0, err
	}

	unused, err := s.Store.Unused(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("finding unused trailers: %w", err)
	}
	removed := map[string]bool{}
	for _, download := range unused {
		if err := s.remove(ctx, download); err != nil {
			return "", 0, err
		}
		removed[download.SiteKey] = true
		result.Removed++
	}

	var used int64
	kept := ready[:0]
	recorded := map[string]bool{}
	for _, download := range ready {
		if removed[download.SiteKey] {
			continue
		}
		_, err := os.Stat(filepath.Join(s.Dir, download.FileName))
		if errors.Is(err, os.ErrNotExist) {
			// Someone deleted the file. Forget it so it can come back.
			if err := s.Store.Delete(ctx, download.SiteKey); err != nil {
				return "", 0, fmt.Errorf("forgetting a missing trailer: %w", err)
			}
			continue
		}
		used += download.Size
		kept = append(kept, download)
		recorded[download.FileName] = true
	}
	if err := s.sweep(recorded); err != nil {
		return "", 0, err
	}
	// Only a lowered limit leaves the folder over it. Oldest downloads go first.
	for _, download := range kept {
		if used <= limit {
			break
		}
		if err := s.remove(ctx, download); err != nil {
			return "", 0, err
		}
		used -= download.Size
		result.Removed++
	}
	return folderID, used, nil
}

// sweep deletes what a server stopped mid-download left behind, and trailers
// without a record, which restoring an older backup leaves.
func (s *Service) sweep(recorded map[string]bool) error {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return fmt.Errorf("reading the trailer folder: %w", err)
	}
	for _, entry := range entries {
		partial := entry.IsDir() && strings.HasPrefix(entry.Name(), partialPrefix)
		unrecorded := entry.Type().IsRegular() && ourFile(entry.Name()) && !recorded[entry.Name()]
		if !partial && !unrecorded {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.Dir, entry.Name())); err != nil {
			return fmt.Errorf("clearing the trailer folder: %w", err)
		}
	}
	return nil
}

// remove deletes the file before its record. If it stops in between, the next
// pass clears the record.
func (s *Service) remove(ctx context.Context, download Download) error {
	if !filepath.IsLocal(download.FileName) {
		return fmt.Errorf("trailer %s has an unsafe file name", download.SiteKey)
	}
	if err := os.Remove(filepath.Join(s.Dir, download.FileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing a trailer: %w", err)
	}
	if err := s.Store.Delete(ctx, download.SiteKey); err != nil {
		return fmt.Errorf("removing a trailer record: %w", err)
	}
	return nil
}

func (s *Service) limit(ctx context.Context) (int64, error) {
	value, err := s.Settings.Get(ctx, SettingLimitGB)
	if err != nil {
		return 0, fmt.Errorf("reading %s: %w", SettingLimitGB, err)
	}
	gb, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
	if err != nil || gb < 1 {
		gb = defaultLimitGB
	}
	return gb * bytesPerGB, nil
}

// retryAfter is how long a trailer waits after it failed again.
func retryAfter(earlierFailures int) time.Duration {
	switch earlierFailures {
	case 0:
		return day
	case 1:
		return 7 * day
	default:
		return 30 * day
	}
}
