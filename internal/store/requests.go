package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CreateFileRequest inserts a new 1-way client file request into SQLite.
func (s *Store) CreateFileRequest(ctx context.Context, req FileRequest) (FileRequest, error) {
	if req.ID == "" || req.Message == "" {
		return FileRequest{}, fmt.Errorf("store: request id and message required: %w", ErrInvalidInput)
	}
	if req.ClientName == "" {
		req.ClientName = "anonymous"
	}
	if req.Status == "" {
		req.Status = "pending"
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	} else {
		req.CreatedAt = req.CreatedAt.UTC()
	}

	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO file_requests (id, client_name, message, status, created_at) VALUES (?, ?, ?, ?, ?)`,
		req.ID, req.ClientName, req.Message, req.Status, req.CreatedAt.Format(time.RFC3339),
	)
	if err != nil {
		return FileRequest{}, fmt.Errorf("store: insert file request: %w", err)
	}
	return req, nil
}

// ListFileRequests returns stored 1-way client file requests newest-first.
func (s *Store) ListFileRequests(ctx context.Context, limit int) ([]FileRequest, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, client_name, message, status, created_at FROM file_requests ORDER BY created_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list file requests: %w", err)
	}
	defer rows.Close()

	out := make([]FileRequest, 0)
	for rows.Next() {
		var r FileRequest
		var createdStr string
		if err := rows.Scan(&r.ID, &r.ClientName, &r.Message, &r.Status, &createdStr); err != nil {
			return nil, fmt.Errorf("store: scan file request: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, createdStr)
		if err != nil {
			return nil, fmt.Errorf("store: parse request created_at: %w", err)
		}
		r.CreatedAt = parsed
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate file requests: %w", err)
	}
	return out, nil
}

// GetFileRequestByID retrieves a single 1-way client file request by UUID, or ErrNotFound.
func (s *Store) GetFileRequestByID(ctx context.Context, id string) (FileRequest, error) {
	var r FileRequest
	var createdStr string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, client_name, message, status, created_at FROM file_requests WHERE id = ?`,
		id,
	).Scan(&r.ID, &r.ClientName, &r.Message, &r.Status, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return FileRequest{}, ErrNotFound
	}
	if err != nil {
		return FileRequest{}, fmt.Errorf("store: get file request %s: %w", id, err)
	}
	parsed, err := time.Parse(time.RFC3339, createdStr)
	if err != nil {
		return FileRequest{}, fmt.Errorf("store: parse request created_at: %w", err)
	}
	r.CreatedAt = parsed
	return r, nil
}

// UpdateFileRequestStatus transitions a file request to "fulfilled" or "dismissed".
func (s *Store) UpdateFileRequestStatus(ctx context.Context, id, status string) (FileRequest, error) {
	if status != "fulfilled" && status != "dismissed" {
		return FileRequest{}, fmt.Errorf("store: invalid file request status %q: %w", status, ErrInvalidInput)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE file_requests SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return FileRequest{}, fmt.Errorf("store: update file request %s: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return FileRequest{}, fmt.Errorf("store: update file request rows affected: %w", err)
	}
	if affected == 0 {
		return FileRequest{}, ErrNotFound
	}
	return s.GetFileRequestByID(ctx, id)
}

// CountPendingRequests returns the count of unaddressed ("pending") 1-way client requests.
func (s *Store) CountPendingRequests(ctx context.Context) (int, error) {
	var count int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM file_requests WHERE status = 'pending'`,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("store: count pending requests: %w", err)
	}
	return count, nil
}

// UpsertWatchedState stores per-client watched status and playback timestamp.
func (s *Store) UpsertWatchedState(ctx context.Context, state WatchedState) error {
	if state.ClientName == "" || state.FileID == "" {
		return fmt.Errorf("store: client name and file id required: %w", ErrInvalidInput)
	}
	watched := 0
	if state.Watched {
		watched = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO watched_state (client_name, file_id, watched, position_seconds, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(client_name, file_id) DO UPDATE SET
			watched = excluded.watched,
			position_seconds = excluded.position_seconds,
			updated_at = excluded.updated_at`,
		state.ClientName, state.FileID, watched, state.PositionSeconds, now,
	)
	if err != nil {
		return fmt.Errorf("store: upsert watched state: %w", err)
	}
	return nil
}

// ListWatchedByClient returns all persisted watched states for a given client username.
func (s *Store) ListWatchedByClient(ctx context.Context, clientName string) ([]WatchedState, error) {
	if clientName == "" {
		return []WatchedState{}, nil
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT client_name, file_id, watched, position_seconds, updated_at
		 FROM watched_state
		 WHERE client_name = ?
		 ORDER BY updated_at DESC`,
		clientName,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list watched state: %w", err)
	}
	defer rows.Close()

	out := make([]WatchedState, 0)
	for rows.Next() {
		var ws WatchedState
		var watchedInt int
		var updStr string
		if err := rows.Scan(&ws.ClientName, &ws.FileID, &watchedInt, &ws.PositionSeconds, &updStr); err != nil {
			return nil, fmt.Errorf("store: scan watched state: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, updStr)
		if err != nil {
			return nil, fmt.Errorf("store: parse watched updated_at: %w", err)
		}
		ws.Watched = watchedInt != 0
		ws.UpdatedAt = parsed
		out = append(out, ws)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate watched state: %w", err)
	}
	return out, nil
}
