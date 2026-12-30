package livetvlegacy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/hdhomerun"
)

const (
	// TunerStatusError marks a tuner whose last scan or firmware update failed.
	TunerStatusError = "error"
	// TunerStatusUpdating marks a tuner that is installing firmware. It is
	// reported while the update runs and never stored, so a server that stops
	// in the middle of one leaves nothing behind.
	TunerStatusUpdating = "updating"

	// tunerDiscoverTimeout bounds how long a scan waits for a device to
	// describe itself before going on to its lineup.
	tunerDiscoverTimeout = 10 * time.Second
	// firmwareRecordingMargin keeps an update from overlapping the start of a
	// scheduled recording.
	firmwareRecordingMargin = 10 * time.Minute
)

var (
	ErrFirmwareUpToDate = errors.New("livetv: this tuner has no firmware update to install")
	ErrFirmwareUpdating = errors.New("livetv: this tuner is installing a firmware update")
	ErrTunerInUse       = errors.New("livetv: this tuner is in use, try again when nobody is watching or recording")
	ErrTunerUnreachable = errors.New("livetv: Prairie couldn't get an answer from this tuner")
)

// discoverTuner asks a stored tuner to describe itself. It fails when the
// address now answers as a different device or does not give its firmware.
func (s *Service) discoverTuner(ctx context.Context, tuner *Tuner) (*hdhomerun.DeviceInfo, error) {
	endpoint := strings.TrimSpace(tuner.DiscoverURL)
	if endpoint == "" {
		endpoint = hdhomerun.DiscoverURLForBase(tuner.BaseURL)
	}
	if err := ValidateMediaFetchURL(endpoint); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, tunerDiscoverTimeout)
	defer cancel()
	info, err := s.hdhr.Discover(ctx, endpoint, "")
	if err != nil {
		return nil, err
	}
	if info == nil || !strings.EqualFold(info.DeviceID, tuner.DeviceID) {
		return nil, errors.New("another device answered at the tuner's address")
	}
	if info.FirmwareVersion == "" {
		return nil, errors.New("the device did not report its firmware")
	}
	return info, nil
}

// saveTunerDetails stores the model, firmware and capabilities a device
// reported. The tuner's identity and address stay as they were added.
func (s *Service) saveTunerDetails(ctx context.Context, tuner *Tuner, info *hdhomerun.DeviceInfo) error {
	tuner.Firmware = info.FirmwareVersion
	tuner.FirmwareUpdate = info.UpgradeAvailable
	tuner.TranscodeCodecs = info.TranscodeCodecs
	if info.ModelNumber != "" {
		tuner.Model = info.ModelNumber
	}
	if info.TunerCount > 0 {
		tuner.TunerCount = info.TunerCount
	}
	return s.store.UpdateTuner(ctx, tuner)
}

// ScanAllTuners rescans every tuner, carrying on past the ones that fail, and
// returns how many were scanned successfully.
func (s *Service) ScanAllTuners(ctx context.Context) (int, error) {
	tuners, err := s.ListTuners(ctx)
	if err != nil {
		return 0, err
	}
	scanned := 0
	var errs []error
	for _, tuner := range tuners {
		err := s.ScanTuner(ctx, tuner.ID)
		switch {
		case err == nil:
			scanned++
		case errors.Is(err, ErrFirmwareUpdating), errors.Is(err, ErrNotFound):
			// The update rescans the tuner itself; a removed tuner needs nothing.
		default:
			errs = append(errs, fmt.Errorf("tuner %s: %w", tuner.DeviceID, err))
		}
	}
	return scanned, errors.Join(errs...)
}

// InstallTunerFirmware starts the firmware update a tuner offers and returns
// once the device has accepted it. The device then restarts by itself, and a
// background wait rescans it when it is back. The returned tuner is the one the
// device accepted the update for.
func (s *Service) InstallTunerFirmware(ctx context.Context, tunerID string) (*Tuner, error) {
	if err := s.requireStore(); err != nil {
		return nil, err
	}
	if err := s.tuners.reserve(tunerID); err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			s.tuners.release(tunerID)
		}
	}()

	tuner, err := s.store.GetTuner(ctx, tunerID)
	if err != nil {
		return nil, err
	}
	if tuner == nil {
		return nil, ErrNotFound
	}
	if err := ValidateMediaFetchURL(tuner.BaseURL); err != nil {
		return nil, err
	}
	info, err := s.discoverTuner(ctx, tuner)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTunerUnreachable, err)
	}
	if err := s.saveTunerDetails(ctx, tuner, info); err != nil {
		return nil, err
	}
	if tuner.FirmwareUpdate == "" {
		return nil, ErrFirmwareUpToDate
	}
	if err := s.ensureTunerIdle(ctx, tuner); err != nil {
		return nil, err
	}

	previous := tuner.Firmware
	// From here on a client that disconnects must not hide an update the device
	// may already have accepted, so the rest outlives the request.
	background := context.WithoutCancel(ctx)
	if err := s.hdhr.InstallFirmware(background, tuner.BaseURL); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTunerUnreachable, err)
	}
	started = true
	s.tuners.markInstalling(tunerID)
	showInstalling(tuner)
	slog.InfoContext(background, "live tv tuner firmware update started", "component", "livetv",
		"tuner_id", tunerID, "from", previous, "to", tuner.FirmwareUpdate)
	go s.finishFirmwareUpdate(background, tunerID, previous)
	return tuner, nil
}

func showInstalling(tuner *Tuner) {
	tuner.Status = TunerStatusUpdating
	tuner.LastError = ""
}

// ensureTunerIdle refuses an update that would interrupt someone. The device is
// asked as well, because other apps can use it without Prairie knowing.
func (s *Service) ensureTunerIdle(ctx context.Context, tuner *Tuner) error {
	if _, err := s.ReclaimStaleSessions(ctx); err != nil {
		return err
	}
	active, err := s.store.ActiveSessionTunerIndices(ctx, tuner.ID)
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return ErrTunerInUse
	}
	channels, err := s.store.ListChannels(ctx, tuner.ID)
	if err != nil {
		return err
	}
	onTuner := make(map[string]struct{}, len(channels))
	for _, ch := range channels {
		onTuner[ch.ID] = struct{}{}
	}
	now := s.now()
	for _, status := range []string{"recording", "scheduled"} {
		recordings, err := s.store.ListRecordings(ctx, status)
		if err != nil {
			return err
		}
		for _, rec := range recordings {
			if _, ok := onTuner[rec.ChannelID]; ok && rec.Stop.After(now) && rec.Start.Before(now.Add(firmwareRecordingMargin)) {
				return ErrTunerInUse
			}
		}
	}
	busy, err := s.hdhr.TunersInUse(ctx, tuner.BaseURL)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrTunerUnreachable, err)
	}
	if busy > 0 {
		return ErrTunerInUse
	}
	return nil
}

// finishFirmwareUpdate waits for the device to come back on new firmware and
// rescans it, because an update can change which channels it receives.
func (s *Service) finishFirmwareUpdate(ctx context.Context, tunerID, previous string) {
	defer s.tuners.release(tunerID)
	waitCtx, cancel := context.WithTimeout(ctx, s.firmwareTimeout)
	defer cancel()
	ticker := time.NewTicker(s.firmwarePoll)
	defer ticker.Stop()

	lastErr := errors.New("the tuner is still on its old firmware")
	for {
		select {
		case <-waitCtx.Done():
			slog.WarnContext(ctx, "live tv tuner firmware update not confirmed", "component", "livetv", "tuner_id", tunerID, "error", lastErr)
			s.failFirmwareUpdate(ctx, tunerID, lastErr)
			return
		case <-ticker.C:
		}
		tuner, err := s.store.GetTuner(waitCtx, tunerID)
		if err != nil {
			lastErr = err
			continue
		}
		if tuner == nil {
			return
		}
		info, err := s.discoverTuner(waitCtx, tuner)
		if err != nil {
			lastErr = err
			continue
		}
		if info.FirmwareVersion == previous {
			lastErr = errors.New("the tuner is still on its old firmware")
			continue
		}
		if err := s.scanTuner(waitCtx, tunerID, info); err != nil {
			lastErr = err
			continue
		}
		slog.InfoContext(ctx, "live tv tuner firmware updated", "component", "livetv", "tuner_id", tunerID, "firmware", info.FirmwareVersion)
		return
	}
}

// failFirmwareUpdate stores why an update was not confirmed, retrying for a
// while because the database may be what failed.
func (s *Service) failFirmwareUpdate(ctx context.Context, tunerID string, cause error) {
	ctx, cancel := context.WithTimeout(ctx, s.firmwareSaveTimeout)
	defer cancel()
	ticker := time.NewTicker(s.firmwarePoll)
	defer ticker.Stop()
	for {
		err := s.saveFirmwareFailure(ctx, tunerID, cause)
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			slog.WarnContext(ctx, "live tv tuner update failure not saved", "component", "livetv", "tuner_id", tunerID, "error", err)
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) saveFirmwareFailure(ctx context.Context, tunerID string, cause error) error {
	tuner, err := s.store.GetTuner(ctx, tunerID)
	if err != nil {
		return err
	}
	if tuner == nil {
		return nil
	}
	tuner.Status = TunerStatusError
	tuner.LastError = "Firmware update not confirmed: " + cause.Error()
	return s.store.UpdateTuner(ctx, tuner)
}
