package adminjob

import (
	"context"
	"slices"

	"github.com/prairie-server/prairie-server/internal/models"
)

// A season or series refresh scans the folder of a present file it holds in
// the library; these find that file.

func (r *ItemRefreshResolver) findSeriesRepresentativeFile(ctx context.Context, seriesID string, libraryID int) (*models.MediaFile, error) {
	episodes, err := r.episodeRepo.ListBySeries(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	if file, err := r.firstPresentEpisodeFile(ctx, episodes, libraryID); err != nil || file != nil {
		return file, err
	}

	files, err := r.fileRepo.GetByContentID(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	return firstPresentFileInLibrary(files, libraryID)
}

func (r *ItemRefreshResolver) findSeasonRepresentativeFile(ctx context.Context, seriesID string, seasonNumber int, seasonID string, libraryID int) (*models.MediaFile, error) {
	var (
		episodes []*models.Episode
		err      error
	)
	if seasonID != "" {
		episodes, err = r.episodeRepo.ListBySeasonID(ctx, seasonID)
	} else {
		episodes, err = r.episodeRepo.ListBySeason(ctx, seriesID, seasonNumber)
	}
	if err != nil {
		return nil, err
	}
	if file, err := r.firstPresentEpisodeFile(ctx, episodes, libraryID); err != nil || file != nil {
		return file, err
	}
	return nil, &ScopeResolutionError{
		StatusCode: 409,
		Message:    ErrScopeHasNoFiles.Error(),
	}
}

// episodeFileChunk is how many episodes' files one query reads. The first
// episodes almost always have one, so a long series is rarely read further.
const episodeFileChunk = 50

// firstPresentEpisodeFile returns the first present file the library holds,
// in episode order, or nil when no episode has one.
func (r *ItemRefreshResolver) firstPresentEpisodeFile(ctx context.Context, episodes []*models.Episode, libraryID int) (*models.MediaFile, error) {
	for chunk := range slices.Chunk(episodes, episodeFileChunk) {
		ids := make([]string, 0, len(chunk))
		for _, episode := range chunk {
			ids = append(ids, episode.ContentID)
		}
		files, err := r.fileRepo.ListByEpisodeIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if file, err := firstPresentFileInLibrary(files[id], libraryID); err == nil {
				return file, nil
			}
		}
	}
	return nil, nil
}

func firstPresentFileInLibrary(files []*models.MediaFile, libraryID int) (*models.MediaFile, error) {
	for _, file := range files {
		if file == nil || file.MissingSince != nil {
			continue
		}
		if libraryID > 0 && file.MediaFolderID != libraryID {
			continue
		}
		return file, nil
	}
	return nil, &ScopeResolutionError{
		StatusCode: 409,
		Message:    ErrScopeHasNoFiles.Error(),
	}
}
