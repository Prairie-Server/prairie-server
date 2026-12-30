package dvr

import (
	"errors"
	"testing"
	"time"
)

func strPtr(v string) *string { return &v }

func newTestService(store *fakeStore, guide *fakeGuide) *Service {
	if guide.fail == nil {
		guide.fail = map[string]bool{}
	}
	return NewService(store, guide, nil, clock)
}

func TestServiceNeedsAStore(t *testing.T) {
	ctx := t.Context()
	var none *Service
	for _, s := range []*Service{none, NewService(nil, nil, nil, nil)} {
		calls := map[string]func() error{
			"ListRecordings":    func() error { _, err := s.ListRecordings(ctx, "", 0, "", false); return err },
			"ScheduleRecording": func() error { _, err := s.ScheduleRecording(ctx, &Recording{}); return err },
			"CancelRecording":   func() error { _, err := s.CancelRecording(ctx, "", 0, "", false); return err },
			"ListSeriesRules":   func() error { _, err := s.ListSeriesRules(ctx, 0, "", false); return err },
			"CreateSeriesRule":  func() error { _, err := s.CreateSeriesRule(ctx, &SeriesRule{}); return err },
			"DeleteSeriesRule":  func() error { return s.DeleteSeriesRule(ctx, "", 0, "", false) },
			"ApplySeriesRules":  func() error { return s.ApplySeriesRules(ctx) },
			"FailDueRecordings": func() error { _, err := s.FailDueRecordings(ctx); return err },
			"ProcessRecordings": func() error { _, _, _, err := s.ProcessRecordings(ctx); return err },
		}
		for name, call := range calls {
			if err := call(); !errors.Is(err, ErrNotConfigured) {
				t.Errorf("%s = %v", name, err)
			}
		}
	}
}

func TestListRecordingsByOwner(t *testing.T) {
	store := newFakeStore(
		Recording{ID: "mine", UserID: 1, ProfileID: "p"},
		Recording{ID: "theirs", UserID: 2, ProfileID: "q"},
	)
	s := newTestService(store, &fakeGuide{})
	mine, err := s.ListRecordings(t.Context(), "", 1, "p", true)
	if err != nil || len(mine) != 1 || mine[0].ID != "mine" {
		t.Fatalf("mine = %+v, %v", mine, err)
	}
	all, err := s.ListRecordings(t.Context(), "", 1, "p", false)
	if err != nil || len(all) != 2 {
		t.Fatalf("all = %+v, %v", all, err)
	}
	store.setFail("ListRecordings", true)
	if _, err := s.ListRecordings(t.Context(), "", 1, "p", true); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestScheduleRecording(t *testing.T) {
	guide := &fakeGuide{
		programs: []Program{
			{ID: "p1", ChannelID: "ch", Title: "News", Start: testNow, Stop: testNow.Add(time.Hour)},
			{ID: "p2", ChannelID: "locked", Title: "Film", Start: testNow, Stop: testNow.Add(time.Hour)},
		},
		channels: []Channel{{ID: "ch"}, {ID: "locked", Encrypted: true}},
	}
	s := newTestService(newFakeStore(), guide)

	got, err := s.ScheduleRecording(t.Context(), &Recording{
		ID: "chosen", ProgramID: "p1", ChannelID: "wrong",
		Path: "/etc/passwd", LibraryItemID: "x", LastError: "x", Status: StatusCompleted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == "chosen" || got.Path != "" || got.LibraryItemID != "" || got.LastError != "" || got.Status != StatusScheduled {
		t.Fatalf("caller set server fields: %+v", got)
	}
	if got.ChannelID != "ch" || got.Title != "News" || !got.Start.Equal(testNow) || !got.Stop.Equal(testNow.Add(time.Hour)) {
		t.Fatalf("program not copied: %+v", got)
	}

	for name, tc := range map[string]struct {
		rec  Recording
		want error
	}{
		"unknown program":   {Recording{ProgramID: "nope"}, ErrNotFound},
		"encrypted channel": {Recording{ProgramID: "p2"}, ErrChannelEncrypted},
		"no times":          {Recording{ChannelID: "ch"}, ErrInvalidArgument},
	} {
		if _, err := s.ScheduleRecording(t.Context(), &tc.rec); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	for _, method := range []string{"Program", "Channel"} {
		guide.fail = map[string]bool{method: true}
		if _, err := s.ScheduleRecording(t.Context(), &Recording{ProgramID: "p1"}); !errors.Is(err, errBoom) {
			t.Errorf("%s failure: err = %v", method, err)
		}
	}
}

func TestCancelRecordingByOwner(t *testing.T) {
	store := newFakeStore(Recording{ID: "rec", UserID: 1, ProfileID: "p", Status: StatusScheduled})
	s := newTestService(store, &fakeGuide{})
	ctx := t.Context()
	if _, err := s.CancelRecording(ctx, "rec", 2, "q", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else's: %v", err)
	}
	if got := store.get("rec").Status; got != StatusScheduled {
		t.Fatalf("someone else cancelled it: %q", got)
	}
	if got, err := s.CancelRecording(ctx, "rec", 1, "p", true); err != nil || got.Status != StatusCancelled {
		t.Fatalf("own = %+v, %v", got, err)
	}
	if _, err := s.CancelRecording(ctx, "gone", 1, "p", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing with owner: %v", err)
	}
	if _, err := s.CancelRecording(ctx, "gone", 0, "", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing as admin: %v", err)
	}
	for _, method := range []string{"CancelRecording", "GetRecording"} {
		store.setFail(method, true)
		if _, err := s.CancelRecording(ctx, "rec", 1, "p", true); !errors.Is(err, errBoom) {
			t.Fatalf("%s failure: %v", method, err)
		}
	}
}

func TestSeriesRulesByOwner(t *testing.T) {
	store := newFakeStore()
	store.rules = []SeriesRule{{ID: "mine", UserID: 1, ProfileID: "p"}, {ID: "theirs", UserID: 2, ProfileID: "q"}}
	s := newTestService(store, &fakeGuide{})
	ctx := t.Context()

	mine, err := s.ListSeriesRules(ctx, 1, "p", true)
	if err != nil || len(mine) != 1 || mine[0].ID != "mine" {
		t.Fatalf("mine = %+v, %v", mine, err)
	}
	if all, err := s.ListSeriesRules(ctx, 1, "p", false); err != nil || len(all) != 2 {
		t.Fatalf("all = %+v, %v", all, err)
	}
	for _, id := range []string{"theirs", "gone"} {
		if err := s.DeleteSeriesRule(ctx, id, 1, "p", true); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete %s: %v", id, err)
		}
	}
	if err := s.DeleteSeriesRule(ctx, "mine", 1, "p", true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeriesRule(ctx, "theirs", 0, "", false); err != nil {
		t.Fatal(err)
	}
	store.setFail("GetSeriesRule", true)
	if err := s.DeleteSeriesRule(ctx, "mine", 1, "p", true); !errors.Is(err, errBoom) {
		t.Fatalf("lookup failure: %v", err)
	}
}

func TestCreateSeriesRule(t *testing.T) {
	s := newTestService(newFakeStore(), &fakeGuide{})
	if _, err := s.CreateSeriesRule(t.Context(), &SeriesRule{TitleMatch: "  "}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("a rule that matches everything: %v", err)
	}
	for _, rule := range []SeriesRule{{SeriesID: "s"}, {ChannelID: strPtr("ch")}, {TitleMatch: "news"}} {
		rule.ID = "chosen"
		if got, err := s.CreateSeriesRule(t.Context(), &rule); err != nil || got.ID == "chosen" {
			t.Fatalf("rule = %+v, %v", got, err)
		}
	}
}

func TestMatchesRule(t *testing.T) {
	news := Program{ChannelID: "ch", SeriesID: "news", Title: "Evening News", IsNew: true}
	repeat := news
	repeat.IsNew = false
	full := SeriesRule{SeriesID: "news", ChannelID: strPtr("ch"), TitleMatch: "evening", NewOnly: true}
	for _, tc := range []struct {
		name string
		rule SeriesRule
		p    Program
		want bool
	}{
		{"every condition", full, news, true},
		{"repeat with new only", full, repeat, false},
		{"other channel", SeriesRule{ChannelID: strPtr("other")}, news, false},
		{"other series", SeriesRule{SeriesID: "other"}, news, false},
		{"other title", SeriesRule{TitleMatch: "matrix"}, news, false},
	} {
		if got := matchesRule(tc.rule, tc.p); got != tc.want {
			t.Errorf("%s: matchesRule = %v", tc.name, got)
		}
	}
}

func TestApplySeriesRules(t *testing.T) {
	program := func(id, channel string) Program {
		return Program{ID: id, ChannelID: channel, SeriesID: "news", Title: "News", Start: testNow, Stop: testNow.Add(time.Hour)}
	}
	store := newFakeStore(Recording{ID: "old", ProgramID: "had", SeriesRuleID: "any", Status: StatusCompleted})
	store.rules = []SeriesRule{
		{ID: "off", SeriesID: "news"},
		{ID: "any", SeriesID: "news", UserID: 1, ProfileID: "p", Enabled: true},
		{ID: "one", ChannelID: strPtr("ch2"), Enabled: true},
	}
	guide := &fakeGuide{
		programs: []Program{program("had", "ch"), program("locked", "enc"), program("a", "ch"), program("b", "ch2")},
		channels: []Channel{{ID: "ch"}, {ID: "ch2"}, {ID: "enc", Encrypted: true}},
	}
	s := newTestService(store, guide)
	for range 2 { // the second pass must add nothing
		if err := s.ApplySeriesRules(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if !guide.until.Equal(testNow.Add(14 * 24 * time.Hour)) {
		t.Fatalf("looked ahead to %v", guide.until)
	}
	scheduled, _ := store.ListRecordings(t.Context(), StatusScheduled)
	var got []string
	for _, rec := range scheduled {
		got = append(got, rec.SeriesRuleID+"/"+rec.ProgramID)
	}
	if len(got) != 3 || got[0] != "any/a" || got[1] != "any/b" || got[2] != "one/b" {
		t.Fatalf("scheduled = %v", got)
	}
	if first := scheduled[0]; first.UserID != 1 || first.ProfileID != "p" || first.Title != "News" || !first.Stop.Equal(testNow.Add(time.Hour)) {
		t.Fatalf("recording = %+v", first)
	}
}

func TestApplySeriesRulesErrors(t *testing.T) {
	for _, method := range []string{"ListSeriesRules", "ListActiveRecordingPairs", "CreateRecording", "UpcomingPrograms", "Channels"} {
		store := newFakeStore()
		store.rules = []SeriesRule{{ID: "r", TitleMatch: "news", Enabled: true}}
		store.fail[method] = true
		guide := &fakeGuide{programs: []Program{{ID: "p", Title: "News"}}, fail: map[string]bool{method: true}}
		if err := newTestService(store, guide).ApplySeriesRules(t.Context()); !errors.Is(err, errBoom) {
			t.Errorf("%s failure: err = %v", method, err)
		}
	}
}

func TestProcessRecordings(t *testing.T) {
	store := newFakeStore(dueRecording("rec"))
	s := newTestService(store, &fakeGuide{})
	if _, _, failed, err := s.ProcessRecordings(t.Context()); err != nil || failed != 3 || store.dueMessage == "" {
		t.Fatalf("without a recorder: failed %d, message %q, %v", failed, store.dueMessage, err)
	}

	recorder := NewRecorder(store, &fakeCapturer{}, t.TempDir(), clock)
	s = NewService(store, &fakeGuide{}, recorder, clock)
	if started, _, _, err := s.ProcessRecordings(t.Context()); err != nil || started != 1 {
		t.Fatalf("with a recorder: started %d, %v", started, err)
	}
}
