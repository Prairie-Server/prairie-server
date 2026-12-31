package handlers

import (
	"context"
	"errors"

	"github.com/prairie-server/prairie-server/internal/subtitles"
	"github.com/prairie-server/prairie-server/internal/subtitles/autofetch"
)

var _ autofetch.Finder = (*SubtitleSearchHandler)(nil)

var errSubtitleFileMissing = errors.New("media file not found")

// SubtitleProvidersConfigured reports whether a search can reach a provider.
func (h *SubtitleSearchHandler) SubtitleProvidersConfigured() bool {
	return h != nil && h.manager != nil && h.mediaResolver != nil && len(h.manager.ProviderNames()) > 0
}

// FindSubtitles searches the providers for the server itself. It checks no
// viewer's access, so no request may reach it.
func (h *SubtitleSearchHandler) FindSubtitles(ctx context.Context, fileID int, language string) (autofetch.Found, error) {
	meta, err := h.mediaResolver.GetMediaFileWithMetadata(ctx, fileID)
	if err != nil {
		return autofetch.Found{}, err
	}
	if meta == nil {
		return autofetch.Found{}, errSubtitleFileMissing
	}
	providers := len(h.manager.ProviderNames())
	resp, apiErr := h.searchAuthorizedSubtitles(ctx, fileID, []string{language})
	if apiErr != nil {
		return autofetch.Found{}, apiErr
	}
	return autofetch.Found{
		Results:    resp.Results,
		Target:     subtitles.DownloadTarget{Season: meta.Season, Episode: meta.Episode, EndEpisode: meta.EpisodeEnd},
		Incomplete: len(resp.Warnings) > 0,
		AllFailed:  providers > 0 && len(resp.Warnings) >= providers,
	}, nil
}

// AddSubtitle downloads a subtitle FindSubtitles returned, times it to the
// audio when automatic sync is on, and offers it to the file's players.
func (h *SubtitleSearchHandler) AddSubtitle(ctx context.Context, req subtitles.DownloadRequest) error {
	_, err := h.downloadAuthorizedSubtitle(ctx, req)
	return err
}
