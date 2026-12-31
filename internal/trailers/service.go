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
	MarkFailed(ctx context.Context, siteKey, message string, next time.Time) error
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
	used, err := s.tidy(ctx, limit, &result)
	if err != nil || result.Disabled {
		return result, err
	}
	if !s.Fetcher.Available() {
		return result, ErrNotInstalled
	}
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return result, fmt.Errorf("creating the trailer folder: %w", err)
	}
	candidates, err := s.Store.Candidates(ctx, s.Now(), passLimit)
	if err != nil {
		return result, fmt.Errorf("finding titles without a trailer: %w", err)
	}
	failures := 0
	for i, candidate := range candidates {
		progress(i, len(candidates))
		if used+maxFileBytes > limit {
			result.Full = true
			return result, nil
		}
		download, err := s.fetch(ctx, candidate.SiteKey)
		if ctx.Err() != nil {
			// Being stopped says nothing about the trailer.
			return result, ctx.Err()
		}
		if err != nil {
			slog.WarnContext(ctx, "trailer download failed", "component", "trailers", "site_key", candidate.SiteKey, "error", err)
			if err := s.Store.MarkFailed(ctx, candidate.SiteKey, err.Error(), s.Now().Add(retryAfter(candidate.Attempts))); err != nil {
				return result, fmt.Errorf("recording a failed trailer download: %w", err)
			}
			result.Failed++
			if failures++; failures >= stopAfter {
				result.Stopped = true
				return result, nil
			}
			continue
		}
		failures = 0
		used += download.Size
		result.Downloaded++
	}
	return result, nil
}

// fetch downloads into a folder of its own and moves the finished file into
// place, so a file under its final name is always complete.
func (s *Service) fetch(ctx context.Context, siteKey string) (Download, error) {
	if !ValidKey(siteKey) {
		return Download{}, errors.New("not a YouTube video id")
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
	download := Download{SiteKey: siteKey, FileName: siteKey + ".mp4", Size: info.Size(), DownloadedAt: s.Now()}
	target := filepath.Join(s.Dir, download.FileName)
	if err := os.Rename(path, target); err != nil {
		return Download{}, err
	}
	// A file without a row would never be found again, so a stop at this point
	// must not lose the row.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	if err := s.Store.MarkReady(saveCtx, download); err != nil {
		_ = os.Remove(target)
		return Download{}, fmt.Errorf("recording a downloaded trailer: %w", err)
	}
	return download, nil
}

// tidy brings the folder and the records in line and returns the bytes in use.
// It only deletes files this package wrote.
func (s *Service) tidy(ctx context.Context, limit int64, result *Result) (int64, error) {
	// Left by a server that was stopped mid-download.
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, fmt.Errorf("reading the trailer folder: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), partialPrefix) {
			_ = os.RemoveAll(filepath.Join(s.Dir, entry.Name()))
		}
	}

	unused, err := s.Store.Unused(ctx)
	if err != nil {
		return 0, fmt.Errorf("finding unused trailers: %w", err)
	}
	for _, download := range unused {
		if err := s.remove(ctx, download); err != nil {
			return 0, err
		}
		result.Removed++
	}

	ready, err := s.Store.Ready(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing downloaded trailers: %w", err)
	}
	var used int64
	kept := ready[:0]
	for _, download := range ready {
		_, err := os.Stat(filepath.Join(s.Dir, download.FileName))
		if errors.Is(err, os.ErrNotExist) {
			// Someone emptied the folder. Forget the file so it can come back.
			if err := s.Store.Delete(ctx, download.SiteKey); err != nil {
				return 0, fmt.Errorf("forgetting a missing trailer: %w", err)
			}
			continue
		}
		used += download.Size
		kept = append(kept, download)
	}
	// Only a lowered limit leaves the folder over it. Oldest downloads go first.
	for _, download := range kept {
		if used <= limit {
			break
		}
		if err := s.remove(ctx, download); err != nil {
			return 0, err
		}
		used -= download.Size
		result.Removed++
	}
	return used, nil
}

// remove deletes the file before its record: a record without a file is
// cleared by the next pass, while a file without a record would stay for good.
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
