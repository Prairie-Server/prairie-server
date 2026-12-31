package autofetch

import (
	"context"
	"sync"
)

// Hook lets the scheduled task and the playback routes reach the Service,
// which the API routes build once the subtitle providers are configured. Every
// method is safe on a nil or unset Hook.
type Hook struct {
	mu      sync.RWMutex
	service *Service
}

// Set connects the service.
func (h *Hook) Set(service *Service) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.service = service
}

// SetTranscriber connects the service's fallback. It does nothing before Set.
func (h *Hook) SetTranscriber(transcriber Transcriber) {
	if service := h.current(); service != nil {
		service.SetTranscriber(transcriber)
	}
}

func (h *Hook) current() *Service {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.service
}

// PlaybackStarted looks for the subtitles the playing file lacks, without
// holding up the playback.
func (h *Hook) PlaybackStarted(ctx context.Context, fileID int) {
	if service := h.current(); service != nil {
		service.PlaybackStarted(ctx, fileID)
	}
}

// Run does one scheduled pass. It returns ErrNotConfigured when the server has
// no subtitle service.
func (h *Hook) Run(ctx context.Context, progress func(done, total int)) (Result, error) {
	service := h.current()
	if service == nil {
		return Result{}, ErrNotConfigured
	}
	return service.Run(ctx, progress)
}
