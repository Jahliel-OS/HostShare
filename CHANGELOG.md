# Changelog

All notable changes to HostShare will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [v0.1.0] - 2026-12-28

### Added
- **Host Engine & Option A API:** Pure-Go (`CGO_ENABLED=0`) SQLite catalog store (`modernc.org/sqlite`), folder indexer with root-jail path canonicalization, deterministic `ETag` generation, HTTP Byte-Range (`206`/`416`/`If-Range`) streaming/download endpoint, lazy thumbnail service (pure-Go images + optional `ffmpeg` frame grab), WebSocket `host_status` heartbeat/shutdown broadcast, and 1-way client file request storage.
- **Embedded Browser Client (`web/src/client`):** Responsive desktop/mobile file gallery with Date/Size/Watched/Random sorting, in-browser video/image streaming modal, 3-tier auto-pause/auto-resume download manager (File System Access API, OPFS worker, native fallback), 1-way file request drawer, and embedded SPA serving via `//go:embed`.
- **Host Admin Console, Tray & Throttling:** Strictly isolated `127.0.0.1` Host Admin listener and Evangelion UI (EVA-UI) Admin Console with runtime theme switcher (`original` / `modern` / `mono`), live telemetry, global upload bandwidth cap, concurrent stream slots, `fsnotify` live folder watcher, cross-platform start-on-login manager, Windows native Win32 system tray (with headless/CLI adapter on macOS & Linux), request inbox, and emergency Go-Offline kill switch.
- **Authentication, Security & Pluggable Transport:** `open`, `static` (Argon2id), and `dynamic` (rotating access code with non-disruptive session continuity) auth modes, per-IP exponential backoff rate limiting, `TrustedProxies` middleware, WebSocket `Origin` enforcement, SQLite audit log and instant session revocation, plus pluggable `direct` and embedded `tsnet` (Private Tailnet + optional Tailscale Funnel) transports.
- **GitHub Hosting & Release Automation:** CI workflow (`.github/workflows/ci.yml`), GoReleaser v2 cross-platform single-binary release pipeline (`.goreleaser.yaml`, `.github/workflows/release.yml`), community issue/PR templates, MIT license, and `.agents/skills/release-prep/SKILL.md`.
