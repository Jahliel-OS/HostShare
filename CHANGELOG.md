# Changelog

All notable changes to HostShare will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [v0.3.0] - 2026-12-30

### Added
- **3-Tier HLS Media Streaming Pipeline:** Added cached `ffprobe` media inspection (`GET /api/v1/files/{id}/media-info`) persisted in SQLite, zero-CPU Tier 2 HLS remuxing for `.mkv`/`.mov` with browser-safe H.264 video (`-c:v copy` + stereo AAC), data-capped Tier 3 on-demand HLS transcoding with quality presets (`original`, `720p`, `480p`), on-demand WebVTT subtitle extraction (`/api/v1/files/{id}/subtitles/{track}.vtt`), bounded concurrent transcode limits with automatic idle/shutdown cleanup, single-entry `STREAM` audit deduplication, and an `hls.js`-powered client video player with quality and subtitle selectors.
- **GPU Hardware-Accelerated Transcoding with CPU Fallback:** Added `internal/media/hwaccel` runtime probing (bounded synthetic test encode) supporting NVENC (`h264_nvenc`), Intel Quick Sync (`h264_qsv`), Apple VideoToolbox (`h264_videotoolbox`), and Linux VAAPI (`h264_vaapi`) for Tier 3 HLS transcodes, with transparent per-stream fallback to CPU `libx264` on early encoder failure, persisted `transcode_hwaccel` Host preference in SQLite, loopback Admin API endpoints, and a Hardware Acceleration panel in the EVA-UI Host Admin Console.
- **Low-Data Image & Inline PDF Previews:** Added `GET /api/v1/files/{id}/preview` to convert non-native (`.heic`, `.tiff`, `.bmp`, `.tga`) or oversized images once into cached WebP previews (`max_width=1920`) while keeping `?download=1` untouched, plus inline `.pdf` preview support (`?intent=preview`) inside the client viewer modal.

### Fixed
- **Persistent Host Data Directory & `tsnet` Reliability:** Stored SQLite databases, `tsnet` state, and media caches in a persistent OS-standard user data directory across updates, added `tsnet` TLS certificate pre-warming at startup, and filtered noisy external TLS scanner handshake errors from Host logs.

## [v0.2.0] - 2026-12-29

### Added
- **Hierarchical Folder Navigation:** Added SQLite relative folder metadata (`rel_dir`, `root_id`, `root_name`) and `GET /api/v1/folders` without exposing absolute Host OS paths, recursive symlink-safe `fsnotify` subdirectory watching/pruning, navigable folder cards with item/subfolder/size rollups, breadcrumb bar + `← Up` button synced with browser Back/Forward history, and cross-folder search with clickable relative folder badges.
- **Natural Alphabetical Sorting:** Added natural numeric-aware Alphabetical (`A–Z` / `Z–A`) sorting (`Episode 2` before `Episode 10`) alongside Date, Size, Watched, and Random sorting for both folders and files, persisted per user in `localStorage`.
- **Evangelion UI (EVA-UI) Client Redesign:** Redesigned the Client Web Application (`LoginGate`, `HeaderBar`, `Toolbar`, `BreadcrumbBar`, `FolderCard`, `FileCard`, `MediaModal`, `RequestDrawer`, and `DownloadTray`) inside `<EvaShell>` with a persisted runtime `Original` | `Modern` | `Mono` theme switcher, Vite-native EVA typography, unobstructed media thumbnails and `<video>`/`<img>` viewer, and responsive 390px mobile layout with zero horizontal overflow.

## [v0.1.1] - 2026-12-28

### Fixed
- **Reliable Client Downloads & Native Streaming Fallback:** Default non-FSA browsers (Safari, Firefox, mobile, plain HTTP/LAN/Tailscale IP origins) and restricted webviews that immediately reject `showSaveFilePicker` to synchronous native `<a href="...?download=1" download>` streaming so PDFs and large `.mkv`/`.mp4` files save straight to disk on the first click with zero JS RAM overhead. Cap opt-in OPFS staging to ≤ 50 MiB with synchronous save handoff and a 60s cleanup window, and raise the download tray above media modals.
- **Single-Flight Download Deduplication:** Guard `DownloadManager` per `fileId` against duplicate parallel chunk loops from rapid double-clicks or WebSocket reconnect flaps, disable/show live progress on Download buttons while transfers are active, and tag FSA chunk requests with `X-HostShare-Transfer-ID`.
- **RFC 5987 Headers & `.mkv` Preview Fallback:** Emit RFC 6266 + RFC 5987 dual `Content-Disposition` headers (`filename="..."` + `filename*=UTF-8''...`) supporting spaces, brackets, and UTF-8 names; enforce `attachment` on `?download=1` / `?intent=download` and non-browser-playable video containers (`.mkv`), and render a direct-download fallback in `MediaModal` instead of mounting `<video>` probes for `.mkv`/`.avi`.
- **Deduplicated `STREAM` vs `DOWNLOAD` Audit Logging:** Filter `HEAD`, `304`/`416`, and tiny browser probes (`bytes=0-1`, `bytes=0-1445`), classify inline playback (`?intent=stream`) as `STREAM` distinct from `DOWNLOAD`, and collapse sequential Range chunks and video seeks per `(session, file, event_type)` via a bounded 5-minute sliding-window deduplicator.

## [v0.1.0] - 2026-12-28

### Added
- **Host Engine & Option A API:** Pure-Go (`CGO_ENABLED=0`) SQLite catalog store (`modernc.org/sqlite`), folder indexer with root-jail path canonicalization, deterministic `ETag` generation, HTTP Byte-Range (`206`/`416`/`If-Range`) streaming/download endpoint, lazy thumbnail service (pure-Go images + optional `ffmpeg` frame grab), WebSocket `host_status` heartbeat/shutdown broadcast, and 1-way client file request storage.
- **Embedded Browser Client (`web/src/client`):** Responsive desktop/mobile file gallery with Date/Size/Watched/Random sorting, in-browser video/image streaming modal, 3-tier auto-pause/auto-resume download manager (File System Access API, OPFS worker, native fallback), 1-way file request drawer, and embedded SPA serving via `//go:embed`.
- **Host Admin Console, Tray & Throttling:** Strictly isolated `127.0.0.1` Host Admin listener and Evangelion UI (EVA-UI) Admin Console with runtime theme switcher (`original` / `modern` / `mono`), live telemetry, global upload bandwidth cap, concurrent stream slots, `fsnotify` live folder watcher, cross-platform start-on-login manager, Windows native Win32 system tray (with headless/CLI adapter on macOS & Linux), request inbox, and emergency Go-Offline kill switch.
- **Authentication, Security & Pluggable Transport:** `open`, `static` (Argon2id), and `dynamic` (rotating access code with non-disruptive session continuity) auth modes, per-IP exponential backoff rate limiting, `TrustedProxies` middleware, WebSocket `Origin` enforcement, SQLite audit log and instant session revocation, plus pluggable `direct` and embedded `tsnet` (Private Tailnet + optional Tailscale Funnel) transports.
- **GitHub Hosting & Release Automation:** CI workflow (`.github/workflows/ci.yml`), GoReleaser v2 cross-platform single-binary release pipeline (`.goreleaser.yaml`, `.github/workflows/release.yml`), community issue/PR templates, MIT license, and `.agents/skills/release-prep/SKILL.md`.
