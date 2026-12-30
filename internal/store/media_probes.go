package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// MediaProbeRecord caches ffprobe metadata for a media item keyed by file_id and ETag.
type MediaProbeRecord struct {
	FileID          string
	ETag            string
	DurationSeconds float64
	Width           int
	Height          int
	VideoCodec      string
	VideoProfile    string
	VideoLevel      int
	PixelFormat     string
	AudioCodec      string
	AudioChannels   int
	SubtitlesJSON   string
	UpdatedAt       time.Time
}

// GetMediaProbe returns a cached probe record matching fileID and etag, or ErrNotFound.
func (s *Store) GetMediaProbe(ctx context.Context, fileID, etag string) (MediaProbeRecord, error) {
	if fileID == "" || etag == "" {
		return MediaProbeRecord{}, ErrNotFound
	}
	var rec MediaProbeRecord
	var updatedStr string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT file_id, etag, duration_seconds, width, height, video_codec, video_profile,
		        video_level, pixel_format, audio_codec, audio_channels, subtitles_json, updated_at
		   FROM media_probes
		  WHERE file_id = ? AND etag = ?`,
		fileID, etag,
	).Scan(
		&rec.FileID,
		&rec.ETag,
		&rec.DurationSeconds,
		&rec.Width,
		&rec.Height,
		&rec.VideoCodec,
		&rec.VideoProfile,
		&rec.VideoLevel,
		&rec.PixelFormat,
		&rec.AudioCodec,
		&rec.AudioChannels,
		&rec.SubtitlesJSON,
		&updatedStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return MediaProbeRecord{}, ErrNotFound
	}
	if err != nil {
		return MediaProbeRecord{}, fmt.Errorf("store: get media probe %s: %w", fileID, err)
	}
	parsed, err := time.Parse(time.RFC3339, updatedStr)
	if err != nil {
		return MediaProbeRecord{}, fmt.Errorf("store: parse media probe updated_at: %w", err)
	}
	rec.UpdatedAt = parsed
	return rec, nil
}

// UpsertMediaProbe stores or updates cached ffprobe metadata for a file.
func (s *Store) UpsertMediaProbe(ctx context.Context, rec MediaProbeRecord) error {
	if rec.FileID == "" || rec.ETag == "" {
		return fmt.Errorf("store: upsert media probe: %w", ErrInvalidInput)
	}
	if rec.SubtitlesJSON == "" {
		rec.SubtitlesJSON = "[]"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO media_probes (
			file_id, etag, duration_seconds, width, height, video_codec, video_profile,
			video_level, pixel_format, audio_codec, audio_channels, subtitles_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(file_id) DO UPDATE SET
			etag = excluded.etag,
			duration_seconds = excluded.duration_seconds,
			width = excluded.width,
			height = excluded.height,
			video_codec = excluded.video_codec,
			video_profile = excluded.video_profile,
			video_level = excluded.video_level,
			pixel_format = excluded.pixel_format,
			audio_codec = excluded.audio_codec,
			audio_channels = excluded.audio_channels,
			subtitles_json = excluded.subtitles_json,
			updated_at = excluded.updated_at`,
		rec.FileID,
		rec.ETag,
		rec.DurationSeconds,
		rec.Width,
		rec.Height,
		rec.VideoCodec,
		rec.VideoProfile,
		rec.VideoLevel,
		rec.PixelFormat,
		rec.AudioCodec,
		rec.AudioChannels,
		rec.SubtitlesJSON,
		now,
	)
	if err != nil {
		return fmt.Errorf("store: upsert media probe %s: %w", rec.FileID, err)
	}
	return nil
}
