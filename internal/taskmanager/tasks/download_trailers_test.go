package tasks

import (
	"context"
	"errors"
	"testing"

	"github.com/prairie-server/prairie-server/internal/trailers"
)

type fakeTrailerDownloader struct {
	result trailers.Result
	err    error
	runs   int
}

func (f *fakeTrailerDownloader) Run(context.Context, func(done, total int)) (trailers.Result, error) {
	f.runs++
	return f.result, f.err
}

type fakeTrailerLock bool

func (l fakeTrailerLock) TryAcquire(context.Context) (func(), bool, error) {
	return func() {}, bool(l), nil
}

func TestDownloadTrailersReports(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name       string
		downloader fakeTrailerDownloader
		message    string
		err        error
	}{
		{"off", fakeTrailerDownloader{result: trailers.Result{Disabled: true, Removed: 2}}, "Trailer downloads are off; removed 2", nil},
		{"no yt-dlp", fakeTrailerDownloader{err: trailers.ErrNotInstalled}, "yt-dlp is not installed on this server", nil},
		{"wrong folder", fakeTrailerDownloader{err: trailers.ErrWrongFolder}, "Nothing was changed: the downloaded trailers are in another folder than the one this server sees. Check that the trailer folder is mounted and shared by every server", nil},
		{"done", fakeTrailerDownloader{result: trailers.Result{Downloaded: 4, Failed: 1}}, "Downloaded 4 trailers; 1 failed", nil},
		{"full", fakeTrailerDownloader{result: trailers.Result{Full: true}}, "Downloaded 0 trailers; stopped at the storage limit", nil},
		{"refused", fakeTrailerDownloader{result: trailers.Result{Failed: 5, Stopped: true}}, "Downloaded 0 trailers; 5 failed; stopped early because YouTube kept refusing downloads", nil},
		{"failed", fakeTrailerDownloader{err: broken}, "Looking for titles without a trailer", broken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			progress := &fakeProgress{}
			err := NewDownloadTrailersTask(nil, &tc.downloader).Execute(t.Context(), progress)
			if !errors.Is(err, tc.err) || progress.lastMessage != tc.message {
				t.Fatalf("message = %q, err = %v", progress.lastMessage, err)
			}
		})
	}
}

func TestDownloadTrailersRunsOnOneServer(t *testing.T) {
	downloader := &fakeTrailerDownloader{}
	task := NewDownloadTrailersTask(nil, downloader)
	for _, tc := range []struct {
		acquired bool
		runs     int
	}{{false, 0}, {true, 1}} {
		task.lock = fakeTrailerLock(tc.acquired)
		if err := task.Execute(t.Context(), &fakeProgress{}); err != nil || downloader.runs != tc.runs {
			t.Fatalf("acquired = %v: runs = %d, err = %v", tc.acquired, downloader.runs, err)
		}
	}
}
