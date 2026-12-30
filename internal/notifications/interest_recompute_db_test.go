package notifications

import (
	"testing"
	"time"
)

// TestRecomputeSeriesNextUpCursorSeriesStatePostgres pins the Next Up cursor and
// next_up_candidate against the production stores: the cursor follows Home's
// anchor and walks past started episodes, completed history anchors a series
// with no completed progress, and newer partial progress suppresses Next Up.
func TestRecomputeSeriesNextUpCursorSeriesStatePostgres(t *testing.T) {
	watchedAt := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	at := func(minutes int) time.Time { return watchedAt.Add(time.Duration(minutes) * time.Minute) }
	for _, tc := range []struct {
		name       string
		c          recomputeCase
		wantCursor int
		wantNextUp bool
	}{
		{
			// The finale's key + 1 matches no episode; fanout lets S02E01
			// through because nothing listed lies between.
			name: "finished season",
			c: recomputeCase{
				episodes: [][2]int{{1, 1}, {1, 2}, {1, 3}},
				progress: []progressAt{{season: 1, number: 1, at: at(0)}, {season: 1, number: 2, at: at(1)}, {season: 1, number: 3, at: at(2)}},
			},
			wantCursor: EpisodeKey(1, 4), wantNextUp: true,
		},
		{
			// S01E02 is listed without a file. The walk stops on it although
			// S01E03 after it is started, so S01E02 notifies when it lands.
			name: "listed episode without a file",
			c: recomputeCase{
				episodes: [][2]int{{1, 1}, {1, 3}},
				fileless: [][2]int{{1, 2}},
				progress: []progressAt{{season: 1, number: 3, at: at(0)}, {season: 1, number: 1, at: at(1)}},
			},
			wantCursor: EpisodeKey(1, 2), wantNextUp: true,
		},
		{
			// The walk stops at the first listed episode not started.
			name: "rewatch with an unwatched episode",
			c: recomputeCase{
				episodes: [][2]int{{1, 1}, {1, 2}, {1, 3}, {1, 4}},
				progress: []progressAt{{season: 1, number: 2, at: at(1)}, {season: 1, number: 4, at: at(2)}, {season: 1, number: 1, at: at(10)}},
			},
			wantCursor: EpisodeKey(1, 3), wantNextUp: true,
		},
		{
			name: "history only",
			c: recomputeCase{
				episodes: [][2]int{{1, 1}, {1, 2}, {1, 3}},
				history:  [][2]int{{1, 1}, {1, 2}},
			},
			wantCursor: EpisodeKey(1, 3), wantNextUp: true,
		},
		{
			name: "partly watched after the last finish",
			c: recomputeCase{
				episodes: [][2]int{{1, 1}, {1, 2}, {1, 3}},
				progress: []progressAt{{season: 1, number: 1, at: at(0)}, {season: 1, number: 2, at: at(1), position: 30}},
			},
			wantCursor: EpisodeKey(1, 3), wantNextUp: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := recomputeSeriesInterest(t, "cursor", tc.c)
			if got.nextExpected == nil || *got.nextExpected != tc.wantCursor {
				t.Errorf("next_expected_episode_key = %v, want %d", got.nextExpected, tc.wantCursor)
			}
			if got.nextUp != tc.wantNextUp {
				t.Errorf("next_up_candidate = %v, want %v", got.nextUp, tc.wantNextUp)
			}
		})
	}
}
