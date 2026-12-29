package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// EnsureSharedRoot registers a canonical shared folder path or returns the existing record.
func (s *Store) EnsureSharedRoot(ctx context.Context, rootPath, label string) (SharedRoot, error) {
	if strings.TrimSpace(rootPath) == "" {
		return SharedRoot{}, fmt.Errorf("store: empty root path: %w", ErrInvalidInput)
	}
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO shared_roots (path, label, created_at) VALUES (?, ?, ?)`,
		rootPath, label, now.Format(time.RFC3339),
	); err != nil {
		return SharedRoot{}, fmt.Errorf("store: insert shared root: %w", err)
	}

	var r SharedRoot
	var createdStr string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, path, label, created_at FROM shared_roots WHERE path = ?`,
		rootPath,
	).Scan(&r.ID, &r.Path, &r.Label, &createdStr)
	if err != nil {
		return SharedRoot{}, fmt.Errorf("store: select shared root: %w", err)
	}
	parsed, err := time.Parse(time.RFC3339, createdStr)
	if err != nil {
		return SharedRoot{}, fmt.Errorf("store: parse root created_at: %w", err)
	}
	r.CreatedAt = parsed
	return r, nil
}

// ListSharedRoots returns all configured shared folders ordered by ID.
func (s *Store) ListSharedRoots(ctx context.Context) ([]SharedRoot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, label, created_at FROM shared_roots ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list shared roots: %w", err)
	}
	defer rows.Close()

	roots := make([]SharedRoot, 0)
	for rows.Next() {
		var r SharedRoot
		var createdStr string
		if err := rows.Scan(&r.ID, &r.Path, &r.Label, &createdStr); err != nil {
			return nil, fmt.Errorf("store: scan shared root: %w", err)
		}
		parsed, err := time.Parse(time.RFC3339, createdStr)
		if err != nil {
			return nil, fmt.Errorf("store: parse root created_at: %w", err)
		}
		r.CreatedAt = parsed
		roots = append(roots, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate shared roots: %w", err)
	}
	return roots, nil
}

// GetSharedRootByID returns a single shared folder by ID, or ErrNotFound.
func (s *Store) GetSharedRootByID(ctx context.Context, id int64) (SharedRoot, error) {
	var r SharedRoot
	var createdStr string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, path, label, created_at FROM shared_roots WHERE id = ?`,
		id,
	).Scan(&r.ID, &r.Path, &r.Label, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return SharedRoot{}, ErrNotFound
	}
	if err != nil {
		return SharedRoot{}, fmt.Errorf("store: get shared root %d: %w", id, err)
	}
	parsed, err := time.Parse(time.RFC3339, createdStr)
	if err != nil {
		return SharedRoot{}, fmt.Errorf("store: parse root created_at: %w", err)
	}
	r.CreatedAt = parsed
	return r, nil
}

// DeleteSharedRoot removes a shared folder and cascades deletion to its indexed media_items.
func (s *Store) DeleteSharedRoot(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM shared_roots WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete shared root %d: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete shared root rows affected: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// CountFiles returns the total number of indexed media items across all shared folders.
func (s *Store) CountFiles(ctx context.Context) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM media_items`).Scan(&count); err != nil {
		return 0, fmt.Errorf("store: count files: %w", err)
	}
	return count, nil
}

// CountFilesByRoot returns a map of shared root ID to indexed file count.
func (s *Store) CountFilesByRoot(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT root_id, COUNT(1) FROM media_items GROUP BY root_id`)
	if err != nil {
		return nil, fmt.Errorf("store: count files by root: %w", err)
	}
	defer rows.Close()

	counts := make(map[int64]int)
	for rows.Next() {
		var rootID int64
		var n int
		if err := rows.Scan(&rootID, &n); err != nil {
			return nil, fmt.Errorf("store: scan count by root: %w", err)
		}
		counts[rootID] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate count by root: %w", err)
	}
	return counts, nil
}

// LookupFileIDByPath returns the existing opaque UUID for (rootID, relPath), or ErrNotFound.
func (s *Store) LookupFileIDByPath(ctx context.Context, rootID int64, relPath string) (string, error) {
	var id string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id FROM media_items WHERE root_id = ? AND rel_path = ?`,
		rootID, relPath,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: lookup file id: %w", err)
	}
	return id, nil
}

// UpsertFile inserts or updates a file record while preserving its opaque UUID on (root_id, rel_path) conflict.
func (s *Store) UpsertFile(ctx context.Context, rec FileRecord) error {
	now := time.Now().UTC().Format(time.RFC3339)
	hasThumb := 0
	if rec.HasThumbnail {
		hasThumb = 1
	}
	relDir := normalizeRelDirValue(rec.RelDir)
	if relDir == "" && strings.ContainsAny(rec.RelPath, "/\\") {
		relDir = deriveRelDirFromRelPath(rec.RelPath)
	}
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO media_items (
			id, root_id, rel_path, rel_dir, name, size_bytes, mime_type, media_type,
			modified_at, mtime_unix_nano, etag, has_thumbnail, poster_rel_path, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(root_id, rel_path) DO UPDATE SET
			rel_dir = excluded.rel_dir,
			name = excluded.name,
			size_bytes = excluded.size_bytes,
			mime_type = excluded.mime_type,
			media_type = excluded.media_type,
			modified_at = excluded.modified_at,
			mtime_unix_nano = excluded.mtime_unix_nano,
			etag = excluded.etag,
			has_thumbnail = excluded.has_thumbnail,
			poster_rel_path = excluded.poster_rel_path,
			updated_at = excluded.updated_at`,
		rec.ID,
		rec.RootID,
		rec.RelPath,
		relDir,
		rec.Name,
		rec.SizeBytes,
		rec.MimeType,
		rec.MediaType,
		rec.ModifiedAt.UTC().Format(time.RFC3339),
		rec.MtimeUnixNano,
		rec.ETag,
		hasThumb,
		rec.PosterRelPath,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: upsert file %q: %w", rec.RelPath, err)
	}
	return nil
}

// PruneRootFiles deletes indexed files under rootID whose rel_path is not in keepRelPaths.
func (s *Store) PruneRootFiles(ctx context.Context, rootID int64, keepRelPaths map[string]struct{}) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, rel_path FROM media_items WHERE root_id = ?`, rootID)
	if err != nil {
		return 0, fmt.Errorf("store: list files for prune: %w", err)
	}
	defer rows.Close()

	var toDelete []string
	for rows.Next() {
		var id, rel string
		if err := rows.Scan(&id, &rel); err != nil {
			return 0, fmt.Errorf("store: scan file for prune: %w", err)
		}
		if _, ok := keepRelPaths[rel]; !ok {
			toDelete = append(toDelete, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("store: iterate files for prune: %w", err)
	}
	if len(toDelete) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store: begin prune tx: %w", err)
	}
	for _, id := range toDelete {
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_items WHERE id = ?`, id); err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("store: delete pruned file %s: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: commit prune tx: %w", err)
	}
	return len(toDelete), nil
}

// ListFiles returns all indexed files joined with their shared root metadata.
func (s *Store) ListFiles(ctx context.Context) ([]FileRecord, error) {
	const query = `
SELECT m.id, m.root_id, r.label, r.path, m.rel_path, m.rel_dir, m.name, m.size_bytes, m.mime_type,
       m.media_type, m.modified_at, m.mtime_unix_nano, m.etag, m.has_thumbnail,
       m.poster_rel_path, m.updated_at
FROM media_items m
JOIN shared_roots r ON r.id = m.root_id
ORDER BY m.modified_at DESC, m.name ASC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("store: list files: %w", err)
	}
	defer rows.Close()

	files := make([]FileRecord, 0)
	for rows.Next() {
		rec, err := scanFileRecord(rows)
		if err != nil {
			return nil, err
		}
		files = append(files, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate files: %w", err)
	}
	return files, nil
}

// GetFileByID returns a single indexed file by its opaque UUID.
func (s *Store) GetFileByID(ctx context.Context, id string) (FileRecord, error) {
	const query = `
SELECT m.id, m.root_id, r.label, r.path, m.rel_path, m.rel_dir, m.name, m.size_bytes, m.mime_type,
       m.media_type, m.modified_at, m.mtime_unix_nano, m.etag, m.has_thumbnail,
       m.poster_rel_path, m.updated_at
FROM media_items m
JOIN shared_roots r ON r.id = m.root_id
WHERE m.id = ?`

	row := s.db.QueryRowContext(ctx, query, id)
	rec, err := scanFileRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return FileRecord{}, ErrNotFound
	}
	if err != nil {
		return FileRecord{}, err
	}
	return rec, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFileRecord(scanner rowScanner) (FileRecord, error) {
	var rec FileRecord
	var modStr, updStr string
	var hasThumb int
	err := scanner.Scan(
		&rec.ID,
		&rec.RootID,
		&rec.RootName,
		&rec.RootPath,
		&rec.RelPath,
		&rec.RelDir,
		&rec.Name,
		&rec.SizeBytes,
		&rec.MimeType,
		&rec.MediaType,
		&modStr,
		&rec.MtimeUnixNano,
		&rec.ETag,
		&hasThumb,
		&rec.PosterRelPath,
		&updStr,
	)
	if err != nil {
		return FileRecord{}, err
	}
	rec.RootName = safeRootLabel(rec.RootName, rec.RootPath, rec.RootID)
	rec.RelDir = normalizeRelDirValue(rec.RelDir)
	if rec.RelDir == "" && strings.ContainsAny(rec.RelPath, "/\\") {
		rec.RelDir = deriveRelDirFromRelPath(rec.RelPath)
	}
	rec.HasThumbnail = hasThumb != 0
	modTime, err := time.Parse(time.RFC3339, modStr)
	if err != nil {
		return FileRecord{}, fmt.Errorf("store: parse modified_at %q: %w", modStr, err)
	}
	updTime, err := time.Parse(time.RFC3339, updStr)
	if err != nil {
		return FileRecord{}, fmt.Errorf("store: parse updated_at %q: %w", updStr, err)
	}
	rec.ModifiedAt = modTime
	rec.UpdatedAt = updTime
	return rec, nil
}

func safeRootLabel(label, rootPath string, rootID int64) string {
	trimmed := strings.TrimSpace(label)
	if trimmed != "" && trimmed != "." && trimmed != "/" && trimmed != "\\" {
		return trimmed
	}
	base := strings.TrimSpace(filepath.Base(rootPath))
	if base != "" && base != "." && base != "/" && base != "\\" {
		return base
	}
	return fmt.Sprintf("Share %d", rootID)
}

func deriveRelDirFromRelPath(relPath string) string {
	slash := strings.ReplaceAll(relPath, "\\", "/")
	cleaned := path.Clean(slash)
	if cleaned == "." || cleaned == "/" || cleaned == "" {
		return ""
	}
	return normalizeRelDirValue(path.Dir(cleaned))
}

func normalizeRelDirValue(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	slash := strings.ReplaceAll(raw, "\\", "/")
	cleaned := path.Clean(slash)
	if cleaned == "." || cleaned == "/" || cleaned == "" {
		return ""
	}
	cleaned = strings.Trim(cleaned, "/")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}
