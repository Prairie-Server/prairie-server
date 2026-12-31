package api

import (
	"context"
	"log/slog"

	"github.com/prairie-server/prairie-server/internal/livetv/carryover"
	"github.com/prairie-server/prairie-server/internal/livetv/epg"
	"github.com/prairie-server/prairie-server/internal/livetv/sourcestore"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/tv"
)

// The carry-over part of the live core: the tuners and channels of Prairie's
// earlier Live TV, copied into the sources at each start until live channels
// are turned on (package carryover). It works beside the start, not in it: a
// setup that cannot be copied leaves live channels as they are.
func init() {
	registerLiveTVPart(liveTVPart{Name: "carryover", Build: buildLiveTVCarryover, Start: startLiveTVCarryover, Close: closeLiveTVCarryover})
}

type liveCarryoverPart struct {
	copier *carryover.Copier
	stop   context.CancelFunc
	done   chan struct{}
}

func buildLiveTVCarryover(deps Dependencies, core *liveTV) error {
	if deps.DB == nil || deps.SecretCipher == nil {
		return nil
	}
	store := sourcestore.New(deps.DB, deps.SecretCipher)
	if core.Events != nil {
		store.ChannelsChanged = func(ctx context.Context, ids []string) { core.Events.ChannelsChanged(ctx, ids...) }
		store.SourceChanged = func(ctx context.Context, id string) { core.Events.SourceChannelsChanged(ctx, id) }
	}
	core.carryoverPart.copier = &carryover.Copier{
		Legacy:   livetvlegacy.NewPgStore(deps.DB),
		Sources:  store,
		Channels: tv.NewRepository(deps.DB),
		Guides:   epg.NewStore(deps.DB, deps.SecretCipher),
		Ledger:   carryover.PgLedger{Pool: deps.DB, Cipher: deps.SecretCipher},
		Lock:     carryover.PgLock(deps.DB),
		LiveOn:   func(ctx context.Context) (bool, error) { return core.LiveEnabled(ctx) },
		Log:      slog.Default(),
	}
	return nil
}

func startLiveTVCarryover(ctx context.Context, core *liveTV) error {
	p := &core.carryoverPart
	if p.copier == nil {
		return nil
	}
	run := func(ctx context.Context, turningOn bool) {
		if err := p.copier.Run(ctx, turningOn); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "live tv: the old setup was not carried over; the next start tries again", "error", err)
		}
	}
	core.OnLiveEnabled(func(ctx context.Context) { run(ctx, true) })
	running, stop := context.WithCancel(ctx)
	p.stop, p.done = stop, make(chan struct{})
	go func() {
		defer close(p.done)
		run(running, false)
	}()
	return nil
}

func closeLiveTVCarryover(ctx context.Context, core *liveTV) error {
	p := &core.carryoverPart
	if p.stop == nil {
		return nil
	}
	p.stop()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
