package store

import (
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a requested record does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidInput is returned when a store mutation receives invalid input.
	ErrInvalidInput = errors.New("invalid input")
)

// SharedRoot represents an approved local filesystem folder exposed by the Host.
type SharedRoot struct {
	ID        int64
	Path      string
	Label     string
	CreatedAt time.Time
}

// FileRecord represents an indexed shared file mapped to an opaque UUID.
type FileRecord struct {
	ID            string
	RootID        int64
	RootName      string
	RootPath      string
	RelPath       string
	RelDir        string
	Name          string
	SizeBytes     int64
	MimeType      string
	MediaType     string
	ModifiedAt    time.Time
	MtimeUnixNano int64
	ETag          string
	HasThumbnail  bool
	PosterRelPath string
	UpdatedAt     time.Time
}

// FileRequest represents a 1-way client-to-host file request.
type FileRequest struct {
	ID         string
	ClientName string
	Message    string
	Status     string
	CreatedAt  time.Time
}

// WatchedState stores per-client playback/watched progress for a file.
type WatchedState struct {
	ClientName      string
	FileID          string
	Watched         bool
	PositionSeconds float64
	UpdatedAt       time.Time
}

// SessionRecord stores an authenticated server-side client session.
type SessionRecord struct {
	ID         string
	TokenHash  string
	Username   string
	ClientIP   string
	UserAgent  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	RevokedAt  *time.Time
}

// AuditLogRecord stores a persisted security or transfer audit event.
type AuditLogRecord struct {
	ID        int64
	EventType string
	Username  string
	ClientIP  string
	SessionID string
	Detail    string
	CreatedAt time.Time
}
