package tasks

import (
	"context"
	"errors"
	"testing"

	"github.com/prairie-server/prairie-server/internal/subtitles/autofetch"
)

type fakeSubtitleDownloader struct {
	result autofetch.Result
	err    error
	runs   int
}

func (f *fakeSubtitleDownloader) Run(context.Context, func(done, total int)) (autofetch.Result, error) {
	f.runs++
	return f.result, f.err
}

type fakeSubtitleLock bool

func (l fakeSubtitleLock) TryAcquire(context.Context) (func(), bool, error) {
	return func() {}, bool(l), nil
}

func TestDownloadMissingSubtitlesReports(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name       string
		downloader fakeSubtitleDownloader
		message    string
		err        error
	}{
		{"off", fakeSubtitleDownloader{result: autofetch.Result{Disabled: true}}, "Automatic subtitle downloads are off", nil},
		{"no provider", fakeSubtitleDownloader{err: autofetch.ErrNotConfigured}, "No subtitle provider is set up", nil},
		{"done", fakeSubtitleDownloader{result: autofetch.Result{Searched: 9, Downloaded: 4}}, "Downloaded 4 subtitles from 9 searches", nil},
		{"transcribing", fakeSubtitleDownloader{result: autofetch.Result{Searched: 3, Transcribing: 2}}, "Downloaded 0 subtitles from 3 searches; making 2 from the audio", nil},
		{"stopped", fakeSubtitleDownloader{result: autofetch.Result{Searched: 5, Stopped: true}}, "Downloaded 0 subtitles from 5 searches; stopped early because the subtitle providers stopped answering", nil},
		{"failed", fakeSubtitleDownloader{err: broken}, "Looking for videos without subtitles", broken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			progress := &fakeProgress{}
			err := NewDownloadMissingSubtitlesTask(nil, &tc.downloader).Execute(t.Context(), progress)
			if !errors.Is(err, tc.err) || progress.lastMessage != tc.message {
				t.Fatalf("message = %q, err = %v", progress.lastMessage, err)
			}
		})
	}
}

func TestDownloadMissingSubtitlesRunsOnOneServer(t *testing.T) {
	downloader := &fakeSubtitleDownloader{}
	task := NewDownloadMissingSubtitlesTask(nil, downloader)
	task.lock = fakeSubtitleLock(false)
	if err := task.Execute(t.Context(), &fakeProgress{}); err != nil || downloader.runs != 0 {
		t.Fatalf("runs = %d, err = %v", downloader.runs, err)
	}
	task.lock = fakeSubtitleLock(true)
	if err := task.Execute(t.Context(), &fakeProgress{}); err != nil || downloader.runs != 1 {
		t.Fatalf("runs = %d, err = %v", downloader.runs, err)
	}
}
