package trailers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/procgroup"
)

const (
	ytDLPBinary     = "yt-dlp"
	downloadTimeout = 10 * time.Minute
	// maxErrorBytes bounds the yt-dlp message kept with a failed download.
	maxErrorBytes = 500
)

// ytDLPFormat asks for H.264 and AAC in MP4, which every Prairie client plays
// without conversion.
const ytDLPFormat = "bv[vcodec^=avc1][height<=1080][ext=mp4]+ba[acodec^=mp4a]/b[vcodec^=avc1][height<=1080][ext=mp4]"

// passedEnv lists the variables yt-dlp gets. It parses pages from the internet
// and runs their scripts, so it must not see the server's own secrets.
var passedEnv = []string{
	"PATH", "HOME", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_OPTIONS",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
}

// YTDLP downloads trailers with the yt-dlp program.
type YTDLP struct {
	// FFmpegPath locates the ffmpeg that joins video and audio. Nil or empty
	// leaves yt-dlp to find it on PATH.
	FFmpegPath func() string
}

// Available reports whether this server has yt-dlp.
func (y *YTDLP) Available() bool {
	_, err := exec.LookPath(ytDLPBinary)
	return err == nil
}

// Fetch downloads the trailer into dir and returns the file it wrote.
func (y *YTDLP) Fetch(ctx context.Context, siteKey, dir string) (string, error) {
	if !ValidKey(siteKey) {
		return "", errors.New("not a YouTube video id")
	}
	binary, err := exec.LookPath(ytDLPBinary)
	if err != nil {
		return "", ErrNotInstalled
	}
	// yt-dlp unpacks itself into its temporary folder and leaves that behind
	// when it is killed, so it gets one that is removed with the download.
	scratch, err := os.MkdirTemp("", "prairie-trailer-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	ffmpeg := ""
	if y.FFmpegPath != nil {
		ffmpeg = y.FFmpegPath()
	}
	cmd := procgroup.CommandContext(ctx, binary, ytDLPArgs(siteKey, dir, ffmpeg)...)
	cmd.Dir = scratch
	cmd.Env = append(childEnv(os.LookupEnv), "TMPDIR="+scratch)
	var stderr tailBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		message := stderr.String()
		if videoRefused(message) {
			return "", fmt.Errorf("%w: yt-dlp: %w: %s", ErrVideo, err, message)
		}
		return "", fmt.Errorf("yt-dlp: %w: %s", err, message)
	}
	path := filepath.Join(dir, "trailer.mp4")
	if _, err := os.Stat(path); err != nil {
		// yt-dlp exits cleanly when a video is over a limit it was given.
		return "", fmt.Errorf("%w: it is live, too long or too large", ErrVideo)
	}
	return path, nil
}

// videoRefused reports whether yt-dlp blames the video rather than this server.
// When in doubt it says no: such failures only count once others succeed.
func videoRefused(message string) bool {
	contains := func(phrase string) bool { return strings.Contains(message, phrase) }
	// YouTube also calls a video unavailable when it is limiting the server.
	if slices.ContainsFunc([]string{"try again", "rate-limited", "not a bot"}, contains) {
		return false
	}
	return slices.ContainsFunc([]string{
		"Private video", "Video unavailable", "has been removed", "no longer available",
		"in your country", "confirm your age", "Join this channel",
	}, contains)
}

func ytDLPArgs(siteKey, dir, ffmpeg string) []string {
	args := []string{
		"--no-config", "--no-playlist", "--no-progress", "--no-cache-dir", "--no-mtime",
		"--js-runtimes", "node",
		"--socket-timeout", "30", "--retries", "3",
		"--match-filters", "duration<=600 & !is_live",
		"--max-filesize", fmt.Sprint(maxFileBytes),
		"--format", ytDLPFormat,
		"--merge-output-format", "mp4",
		// Playback can start before the whole file has arrived.
		"--postprocessor-args", "Merger+ffmpeg_o:-movflags +faststart",
		"--paths", dir,
		"--output", "trailer.%(ext)s",
	}
	if filepath.IsAbs(ffmpeg) {
		args = append(args, "--ffmpeg-location", ffmpeg)
	}
	return append(args, "--", "https://www.youtube.com/watch?v="+siteKey)
}

func childEnv(lookup func(string) (string, bool)) []string {
	env := make([]string, 0, len(passedEnv)+1)
	for _, name := range passedEnv {
		if value, ok := lookup(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// tailBuffer keeps the end of what is written to it, where yt-dlp reports the
// error that stopped it.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if extra := len(b.data) - maxErrorBytes; extra > 0 {
		b.data = append(b.data[:0], b.data[extra:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	return strings.ToValidUTF8(string(bytes.TrimSpace(b.data)), "")
}
