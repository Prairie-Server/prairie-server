// Package dvr schedules and records live television.
//
// It owns recordings and series rules, and nothing about how a channel is
// received. The guide and the running stream come in through Guide and
// Capturer, so the same scheduler can record from any Live TV backend.
package dvr

import (
	"context"
	"errors"
	"time"
)

// Recording statuses.
const (
	StatusScheduled = "scheduled"
	StatusRecording = "recording"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

var (
	ErrNotFound        = errors.New("livetv: not found")
	ErrInvalidArgument = errors.New("livetv: invalid argument")
	// ErrChannelEncrypted means the broadcaster protects the channel with DRM,
	// so no tuner will hand Prairie a stream for it.
	ErrChannelEncrypted = errors.New("livetv: this channel is encrypted and can't be watched or recorded")
	ErrNotConfigured    = errors.New("livetv service not configured")
	// ErrNotReady is returned by a Capturer whose source is briefly out of
	// service. The recording stays scheduled and the next pass tries again.
	ErrNotReady = errors.New("livetv: channel source is not ready")
	// ErrYielded ends a capture that this server may no longer make, while the
	// recording itself is still wanted. The recording stays as it is, for the
	// next pass, here or on another server, to carry on (AppendingCapturer).
	ErrYielded = errors.New("livetv: recording handed over")
	// ErrAlreadyScheduled is returned by a Store when the series rule already
	// has a recording of the airing.
	ErrAlreadyScheduled = errors.New("livetv: this airing is already scheduled")
)

type Recording struct {
	ID            string    `json:"id"`
	ProgramID     string    `json:"program_id,omitempty"`
	ChannelID     string    `json:"channel_id"`
	SeriesRuleID  string    `json:"series_rule_id,omitempty"`
	UserID        int       `json:"user_id,omitempty"`
	ProfileID     string    `json:"profile_id,omitempty"`
	Status        string    `json:"status"`
	Path          string    `json:"path,omitempty"`
	LibraryItemID string    `json:"library_item_id,omitempty"`
	Start         time.Time `json:"start"`
	Stop          time.Time `json:"stop"`
	Title         string    `json:"title"`
	LastError     string    `json:"last_error,omitempty"`
}

type SeriesRule struct {
	ID         string  `json:"id"`
	SeriesID   string  `json:"series_id"`
	ChannelID  *string `json:"channel_id,omitempty"`
	UserID     int     `json:"user_id,omitempty"`
	ProfileID  string  `json:"profile_id,omitempty"`
	TitleMatch string  `json:"title_match"`
	NewOnly    bool    `json:"new_only"`
	KeepLast   int     `json:"keep_last"`
	Enabled    bool    `json:"enabled"`
}

// Program is the part of a guide entry that scheduling needs.
type Program struct {
	ID        string
	ChannelID string
	SeriesID  string
	Title     string
	Start     time.Time
	Stop      time.Time
	IsNew     bool
}

// Channel is the part of a channel that scheduling needs.
type Channel struct {
	ID        string
	Encrypted bool
}

// Guide is the Live TV backend's listings.
type Guide interface {
	// Program returns nil when there is no such program.
	Program(ctx context.Context, id string) (*Program, error)
	// UpcomingPrograms lists programs that have yet to end and start by until.
	UpcomingPrograms(ctx context.Context, until time.Time) ([]Program, error)
	// Channel returns nil when there is no such channel.
	Channel(ctx context.Context, id string) (*Channel, error)
	Channels(ctx context.Context) ([]Channel, error)
}

// CaptureRequest asks for a channel to be written to a file.
type CaptureRequest struct {
	ID        string
	ChannelID string
	// UserID and ProfileID own the recording.
	UserID     int
	ProfileID  string
	OutputPath string
	// StartAt is when the programme starts, which may be after the capture does.
	StartAt time.Time
	// StopAt ends the capture if nothing closed it before then.
	StopAt time.Time
}

// Capture is a channel being written to a file.
type Capture interface {
	// Done is closed when the capture has ended for any reason.
	Done() <-chan struct{}
	// Err says why a capture ended, once Done is closed. A capture that ran its
	// course without getting anything says why it got nothing.
	Err() error
	Close() error
	Path() string
}

// Capturer starts captures on the Live TV backend.
type Capturer interface {
	// Start begins a capture. On success release is never nil, and the recorder
	// calls it once the recording is stored as running: until then the backend
	// must not treat the source as idle.
	Start(ctx context.Context, req CaptureRequest) (capture Capture, release func(), err error)
}

// AppendingCapturer is a Capturer that adds to the file a recording already
// has. Its recordings survive a restart: the pass after one carries on where the
// file stops. They also start early, and get their tail.
type AppendingCapturer interface {
	Capturer
	// Lead is how long before its start a recording is captured, which leaves
	// the capturer time to find a free source.
	Lead() time.Duration
}

// Store keeps recordings and series rules.
type Store interface {
	ListRecordings(ctx context.Context, status string) ([]Recording, error)
	GetRecording(ctx context.Context, id string) (*Recording, error)
	CreateRecording(ctx context.Context, rec *Recording) (*Recording, error)
	UpdateRecording(ctx context.Context, rec *Recording) (*Recording, error)
	CancelRecording(ctx context.Context, id string) (*Recording, error)
	RecordingExists(ctx context.Context, programID, seriesRuleID string) (bool, error)
	// ListActiveRecordingPairs returns the PairKey of every non-cancelled
	// recording, for bulk series-rule matching without N×M lookups.
	ListActiveRecordingPairs(ctx context.Context) (map[string]struct{}, error)
	FailDueRecordings(ctx context.Context, now time.Time, message string) (int, error)

	ListSeriesRules(ctx context.Context) ([]SeriesRule, error)
	GetSeriesRule(ctx context.Context, id string) (*SeriesRule, error)
	CreateSeriesRule(ctx context.Context, rule *SeriesRule) (*SeriesRule, error)
	DeleteSeriesRule(ctx context.Context, id string) error
}

// PairKey identifies the recording a series rule made for a program.
func PairKey(programID, seriesRuleID string) string {
	return programID + "\x00" + seriesRuleID
}

// OwnerMatches reports whether a row belongs to the calling user and profile.
func OwnerMatches(ownerUser int, ownerProfile string, userID int, profileID string) bool {
	// Unscoped legacy rows are not visible to non-admin callers (enforceOwner path).
	if ownerUser == 0 && ownerProfile == "" {
		return false
	}
	if ownerUser != 0 && ownerUser != userID {
		return false
	}
	if ownerProfile != "" && profileID != "" && ownerProfile != profileID {
		return false
	}
	return true
}
