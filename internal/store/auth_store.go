package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CreateSession persists a newly minted authenticated client session.
func (s *Store) CreateSession(ctx context.Context, rec SessionRecord) (SessionRecord, error) {
	if rec.ID == "" || rec.TokenHash == "" || rec.Username == "" {
		return SessionRecord{}, fmt.Errorf("store: create session missing required fields: %w", ErrInvalidInput)
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.LastSeenAt.IsZero() {
		rec.LastSeenAt = rec.CreatedAt
	}
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = rec.CreatedAt.Add(24 * time.Hour)
	}

	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO sessions (id, token_hash, username, client_ip, user_agent, created_at, expires_at, last_seen_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, '')`,
		rec.ID,
		rec.TokenHash,
		rec.Username,
		rec.ClientIP,
		rec.UserAgent,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
		rec.ExpiresAt.UTC().Format(time.RFC3339Nano),
		rec.LastSeenAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return SessionRecord{}, fmt.Errorf("store: create session: %w", err)
	}
	return rec, nil
}

// GetSessionByTokenHash fetches a session record by its SHA-256 token hash.
func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (SessionRecord, error) {
	row := s.db.QueryRowContext(
		ctx,
		`SELECT id, token_hash, username, client_ip, user_agent, created_at, expires_at, last_seen_at, revoked_at
		 FROM sessions WHERE token_hash = ?`,
		tokenHash,
	)
	rec, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, ErrNotFound
	}
	if err != nil {
		return SessionRecord{}, fmt.Errorf("store: get session by token hash: %w", err)
	}
	return rec, nil
}

// GetSessionByID fetches a session record by its opaque session ID.
func (s *Store) GetSessionByID(ctx context.Context, id string) (SessionRecord, error) {
	row := s.db.QueryRowContext(
		ctx,
		`SELECT id, token_hash, username, client_ip, user_agent, created_at, expires_at, last_seen_at, revoked_at
		 FROM sessions WHERE id = ?`,
		id,
	)
	rec, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionRecord{}, ErrNotFound
	}
	if err != nil {
		return SessionRecord{}, fmt.Errorf("store: get session by id: %w", err)
	}
	return rec, nil
}

// TouchSession updates last_seen_at and latest client IP for an active session.
func (s *Store) TouchSession(ctx context.Context, id, clientIP string, seenAt time.Time) error {
	if seenAt.IsZero() {
		seenAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(
		ctx,
		`UPDATE sessions SET last_seen_at = ?, client_ip = ? WHERE id = ? AND revoked_at = ''`,
		seenAt.UTC().Format(time.RFC3339Nano),
		clientIP,
		id,
	)
	if err != nil {
		return fmt.Errorf("store: touch session: %w", err)
	}
	return nil
}

// ListActiveSessions returns non-revoked, non-expired sessions ordered newest first.
func (s *Store) ListActiveSessions(ctx context.Context, now time.Time) ([]SessionRecord, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, token_hash, username, client_ip, user_agent, created_at, expires_at, last_seen_at, revoked_at
		 FROM sessions
		 WHERE revoked_at = '' AND expires_at > ?
		 ORDER BY last_seen_at DESC, created_at DESC`,
		now.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return nil, fmt.Errorf("store: list active sessions: %w", err)
	}
	defer rows.Close()

	out := make([]SessionRecord, 0)
	for rows.Next() {
		rec, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan session: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate sessions: %w", err)
	}
	return out, nil
}

// RevokeSession marks an active session as revoked immediately.
func (s *Store) RevokeSession(ctx context.Context, id string, revokedAt time.Time) (SessionRecord, error) {
	if revokedAt.IsZero() {
		revokedAt = time.Now().UTC()
	}
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at = ''`,
		revokedAt.UTC().Format(time.RFC3339Nano),
		id,
	)
	if err != nil {
		return SessionRecord{}, fmt.Errorf("store: revoke session: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return SessionRecord{}, fmt.Errorf("store: revoke session rows affected: %w", err)
	}
	if affected == 0 {
		existing, getErr := s.GetSessionByID(ctx, id)
		if getErr != nil {
			return SessionRecord{}, getErr
		}
		return existing, nil
	}
	return s.GetSessionByID(ctx, id)
}

// InsertAuditLog appends an immutable security or transfer audit entry.
func (s *Store) InsertAuditLog(ctx context.Context, rec AuditLogRecord) (AuditLogRecord, error) {
	if rec.EventType == "" {
		return AuditLogRecord{}, fmt.Errorf("store: audit log missing event_type: %w", ErrInvalidInput)
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	res, err := s.db.ExecContext(
		ctx,
		`INSERT INTO audit_logs (event_type, username, client_ip, session_id, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		rec.EventType,
		rec.Username,
		rec.ClientIP,
		rec.SessionID,
		rec.Detail,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return AuditLogRecord{}, fmt.Errorf("store: insert audit log: %w", err)
	}
	if id, err := res.LastInsertId(); err == nil {
		rec.ID = id
	}
	return rec, nil
}

// ListAuditLogs returns the most recent security & download audit entries newest first.
func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]AuditLogRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, event_type, username, client_ip, session_id, detail, created_at
		 FROM audit_logs
		 ORDER BY id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list audit logs: %w", err)
	}
	defer rows.Close()

	out := make([]AuditLogRecord, 0)
	for rows.Next() {
		var rec AuditLogRecord
		var createdStr string
		if err := rows.Scan(&rec.ID, &rec.EventType, &rec.Username, &rec.ClientIP, &rec.SessionID, &rec.Detail, &createdStr); err != nil {
			return nil, fmt.Errorf("store: scan audit log: %w", err)
		}
		rec.CreatedAt, _ = parseTimestamp(createdStr)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate audit logs: %w", err)
	}
	return out, nil
}

type sessionScanner interface {
	Scan(dest ...any) error
}

func scanSession(row sessionScanner) (SessionRecord, error) {
	var rec SessionRecord
	var createdStr, expiresStr, lastSeenStr, revokedStr string
	if err := row.Scan(
		&rec.ID,
		&rec.TokenHash,
		&rec.Username,
		&rec.ClientIP,
		&rec.UserAgent,
		&createdStr,
		&expiresStr,
		&lastSeenStr,
		&revokedStr,
	); err != nil {
		return SessionRecord{}, err
	}
	rec.CreatedAt, _ = parseTimestamp(createdStr)
	rec.ExpiresAt, _ = parseTimestamp(expiresStr)
	rec.LastSeenAt, _ = parseTimestamp(lastSeenStr)
	if revokedStr != "" {
		if t, err := parseTimestamp(revokedStr); err == nil {
			rec.RevokedAt = &t
		}
	}
	return rec, nil
}

func parseTimestamp(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}
