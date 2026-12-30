package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Store provides pure-Go SQLite persistence for Host metadata.
type Store struct {
	db *sql.DB
}

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial_schema",
		sql: `
CREATE TABLE IF NOT EXISTS settings (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS shared_roots (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	path       TEXT NOT NULL UNIQUE,
	label      TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS media_items (
	id              TEXT PRIMARY KEY,
	root_id         INTEGER NOT NULL REFERENCES shared_roots(id) ON DELETE CASCADE,
	rel_path        TEXT NOT NULL,
	name            TEXT NOT NULL,
	size_bytes      INTEGER NOT NULL,
	mime_type       TEXT NOT NULL,
	media_type      TEXT NOT NULL,
	modified_at     TEXT NOT NULL,
	mtime_unix_nano INTEGER NOT NULL,
	etag            TEXT NOT NULL,
	has_thumbnail   INTEGER NOT NULL DEFAULT 0,
	poster_rel_path TEXT NOT NULL DEFAULT '',
	updated_at      TEXT NOT NULL,
	UNIQUE(root_id, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_media_items_root_id ON media_items(root_id);
CREATE INDEX IF NOT EXISTS idx_media_items_modified_at ON media_items(modified_at);

CREATE TABLE IF NOT EXISTS file_requests (
	id          TEXT PRIMARY KEY,
	client_name TEXT NOT NULL,
	message     TEXT NOT NULL,
	status      TEXT NOT NULL DEFAULT 'pending',
	created_at  TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_file_requests_created_at ON file_requests(created_at DESC);

CREATE TABLE IF NOT EXISTS watched_state (
	client_name      TEXT NOT NULL,
	file_id          TEXT NOT NULL REFERENCES media_items(id) ON DELETE CASCADE,
	watched          INTEGER NOT NULL DEFAULT 0,
	position_seconds REAL NOT NULL DEFAULT 0,
	updated_at       TEXT NOT NULL,
	PRIMARY KEY (client_name, file_id)
);
`,
	},
	{
		version: 2,
		name:    "auth_sessions_and_audit",
		sql: `
CREATE TABLE IF NOT EXISTS sessions (
	id           TEXT PRIMARY KEY,
	token_hash   TEXT NOT NULL UNIQUE,
	username     TEXT NOT NULL,
	client_ip    TEXT NOT NULL,
	user_agent   TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	expires_at   TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	revoked_at   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_sessions_revoked_at ON sessions(revoked_at);

CREATE TABLE IF NOT EXISTS audit_logs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	event_type TEXT NOT NULL,
	username   TEXT NOT NULL DEFAULT '',
	client_ip  TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	detail     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created_at ON audit_logs(created_at DESC);
`,
	},
	{
		version: 3,
		name:    "media_items_rel_dir",
		sql: `
ALTER TABLE media_items ADD COLUMN rel_dir TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_media_items_root_rel_dir ON media_items(root_id, rel_dir);
`,
	},
	{
		version: 4,
		name:    "media_probes_cache",
		sql: `
CREATE TABLE IF NOT EXISTS media_probes (
	file_id          TEXT PRIMARY KEY REFERENCES media_items(id) ON DELETE CASCADE,
	etag             TEXT NOT NULL,
	duration_seconds REAL NOT NULL DEFAULT 0,
	width            INTEGER NOT NULL DEFAULT 0,
	height           INTEGER NOT NULL DEFAULT 0,
	video_codec      TEXT NOT NULL DEFAULT '',
	video_profile    TEXT NOT NULL DEFAULT '',
	video_level      INTEGER NOT NULL DEFAULT 0,
	pixel_format     TEXT NOT NULL DEFAULT '',
	audio_codec      TEXT NOT NULL DEFAULT '',
	audio_channels   INTEGER NOT NULL DEFAULT 0,
	subtitles_json   TEXT NOT NULL DEFAULT '[]',
	updated_at       TEXT NOT NULL
);
`,
	},
}

// Open initializes the SQLite database in WAL mode and runs explicit migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("store: empty db path: %w", ErrInvalidInput)
	}
	if dbPath != ":memory:" {
		parent := filepath.Dir(dbPath)
		if parent != "" && parent != "." {
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return nil, fmt.Errorf("store: create db directory %q: %w", parent, err)
			}
		}
	}

	dsn := buildDSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	// Single connection eliminates SQLITE_BUSY writer lock contention and keeps idle RAM low.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: ping sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.configurePragmas(ctx, dbPath == ":memory:"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite database cleanly.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func buildDSN(dbPath string) string {
	if dbPath == ":memory:" {
		return ":memory:"
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		absPath = dbPath
	}
	slashPath := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := url.URL{
		Scheme: "file",
		Path:   slashPath,
	}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Store) configurePragmas(ctx context.Context, inMemory bool) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if !inMemory {
		pragmas = append(pragmas,
			"PRAGMA journal_mode = WAL;",
			"PRAGMA synchronous = NORMAL;",
		)
	}
	for _, stmt := range pragmas {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("store: exec pragma %q: %w", stmt, err)
		}
	}
	return nil
}

func (s *Store) migrate(ctx context.Context) error {
	const createTable = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	name       TEXT NOT NULL,
	applied_at TEXT NOT NULL
);`
	if _, err := s.db.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("store: ensure schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists int
		err := s.db.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`,
			m.version,
		).Scan(&exists)
		if err != nil {
			return fmt.Errorf("store: check migration %d: %w", m.version, err)
		}
		if exists > 0 {
			continue
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("store: begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, datetime('now'))`,
			m.version, m.name,
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %d: %w", m.version, err)
		}
	}
	return nil
}
