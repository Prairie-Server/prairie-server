package api

import (
	"context"
	"log/slog"

	"github.com/prairie-server/prairie-server/internal/api/handlers"
	"github.com/prairie-server/prairie-server/internal/envutil"
	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetv/epg"
	"github.com/prairie-server/prairie-server/internal/livetv/guideprovider"
	"github.com/prairie-server/prairie-server/internal/taskmanager"
)

// The guide part of the live core (docs/architecture/tv-live-contract.md,
// "Guide data"): guide sources, their refresh, publication into the guide
// and retention.
func init() {
	registerLiveTVPart(liveTVPart{Name: "guide", Build: buildLiveTVGuide, Start: startLiveTVGuide, Close: closeLiveTVGuide})
}

type liveTVGuideStart struct {
	tasks *taskmanager.TaskManager
	run   []taskmanager.Task
}

func buildLiveTVGuide(deps Dependencies, core *liveTV) error {
	if deps.DB == nil {
		// No guide without the database; the guide routes answer 501.
		return nil
	}
	store := epg.NewStore(deps.DB, deps.SecretCipher)
	publisher := epg.NewPublisher(deps.DB)
	publisher.Cipher = deps.SecretCipher
	publisher.Changed = func(ctx context.Context, channelIDs []string) { core.Events.ScheduleChanged(ctx, channelIDs) }
	publisher.SourcesChanged = func(ctx context.Context, sourceIDs []string) { core.Events.SourceSchedulesChanged(ctx, sourceIDs...) }
	refresher := &epg.Refresher{Store: store, Publisher: publisher, Parser: &epg.Parser{},
		Reader: guideprovider.New(&epg.Opener{ImportDir: envutil.Getenv(livetv.ImportDirEnv)}, guideprovider.PgChannels{Pool: deps.DB}, store, slog.Default()),
		Logger: slog.Default()}
	admin := &handlers.TVLiveGuide{Store: store, Refresher: refresher, Jobs: core.Jobs, Events: core.Events, Logger: slog.Default(),
		Requests: core.GuideRequests}
	core.GuideStore, core.GuidePublisher, core.GuideAdmin = store, publisher, admin
	if deps.TaskManager != nil {
		core.guideStart = liveTVGuideStart{tasks: deps.TaskManager, run: []taskmanager.Task{
			&epg.PruneTask{Publisher: publisher, Enabled: core.LiveEnabled},
			&handlers.TVGuideRefreshTask{Guide: admin, Enabled: core.LiveEnabled},
		}}
	}
	return nil
}

// startLiveTVGuide schedules the deletion of old rows (at start and every
// six hours) and the scheduled refresh as task manager tasks: no timer of the
// part's own, so on a deployment of several servers each firing runs once.
func startLiveTVGuide(_ context.Context, core *liveTV) error {
	for _, task := range core.guideStart.run {
		core.guideStart.tasks.Register(task)
	}
	return nil
}

func closeLiveTVGuide(_ context.Context, core *liveTV) error {
	for _, task := range core.guideStart.run {
		core.guideStart.tasks.Unregister(task.Key())
	}
	return nil
}
