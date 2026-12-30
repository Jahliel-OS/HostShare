# HostShare Machine Transfer & Session Handoff

Generated: `2026-12-29`
Repository: `https://github.com/Jahliel-OS/HostShare`
Base Branch / Latest Tag: `main` (`c7e05f7`) / `v0.2.0`
Transfer Branch: `handoff/machine-transfer`

---

## 1. Current Milestone, Completed Work & Exact Next Task

### Completed Milestones & Releases (All Shipped on `main`)
- **Milestone 1 (`v0.1.0`):** Pure-Go (`CGO_ENABLED=0`) SQLite catalog store (`modernc.org/sqlite`), folder indexer with root-jail canonicalization and deterministic `ETag`s, Option A Control Plane (REST + `/api/v1/ws` heartbeat & graceful `shutting_down` broadcast), Option A Data Plane (`GET /api/v1/files/{id}/content` with `Accept-Ranges`, `Range`, `If-Range`, `nosniff`), pure-Go image thumbnails + optional `ffmpeg` video frame grabber, and 1-way file requests (`POST /api/v1/requests`).
- **Milestone 2 (`v0.1.0`):** React 19 + TypeScript (`strict: true`) + Vite browser Client embedded via `//go:embed all:dist` in `web/embed.go`, responsive gallery, media modal with auto-pause/resume on WS reconnect, 3-tier download manager (`web/src/client/download/`), and 1-way request modal.
- **Milestone 3 (`v0.1.0`):** Strictly isolated `127.0.0.1` Host Admin listener (`/admin/api/v1/*` + `web/admin.html`), Evangelion UI (EVA-UI) Host Admin Console (`original` / `modern` / `mono`), pure-Go Win32 system tray (`internal/tray/tray_windows.go`) + headless `!windows` adapter, cross-platform start-on-login (`internal/autostart`), `fsnotify` live folder watcher, upload bandwidth + concurrent stream slot limiter, request inbox, and emergency Go-Offline kill switch.
- **Milestone 4 (`v0.1.0`):** `open`, `static` (Argon2id), and `dynamic` (rotating code that never disrupts active sessions or downloads) auth modes, per-IP exponential backoff rate limiting, `TrustedProxies` middleware, WebSocket `Origin` validation, SQLite audit log + instant session revocation, and pluggable `direct` / embedded Tailscale `tsnet` transport (Private Tailnet + optional Tailscale Funnel HTTPS `*.ts.net`).
- **GitHub Hosting & Release Pipeline (`v0.1.0`):** `.github/workflows/ci.yml`, `.github/workflows/release.yml`, `.goreleaser.yaml` (5 pure-Go targets + SHA-256 `checksums.txt`), `README.md`, MIT `LICENSE`, issue/PR templates, and `.agents/skills/release-prep/SKILL.md`.
- **Download & Audit Reliability Release (`v0.1.1`):**
  - Explicit `?download=1` / `?intent=download` vs `?intent=stream`, RFC 6266 + RFC 5987 dual `Content-Disposition`, and `.mkv`/`.avi` direct-download fallback (never mounted in `<video>`).
  - Synchronous native `<a href="...?download=1" download>` default for non-FSA / non-HTTPS origins; instant-abort (`< 150 ms`) webview fallback for `showSaveFilePicker`; strict single-flight per `fileId` (`AbortController` + generation counter + `X-HostShare-Transfer-ID`); opt-in OPFS capped at `<= 50 MiB` with 60s revoke delay; download tray layered at `z-index: 50`.
  - Deduplicated `STREAM` vs `DOWNLOAD` audit logging (filters `HEAD`, `304`/`416`, and tiny probes `bytes=0-1`, `bytes=0-1445`; 5-minute sliding window per `(session, file, event_type)`).
- **Hierarchical Folders, Natural Sort & Client EVA-UI Release (`v0.2.0`):**
  - SQLite v3 migration (`media_items.rel_dir`), `GET /api/v1/folders`, symlink-safe recursive `fsnotify` subdirectory watching/pruning, zero leakage of absolute Host OS paths.
  - Client folder cards (recursive item/subfolder/byte rollups), breadcrumb bar + `← Up` synced with URL query / browser history, cross-folder search with clickable folder badges, and natural alphabetical sorting (`A–Z` / `Z–A`, `Episode 2` < `Episode 10`) persisted in `localStorage`.
  - Client Web App redesigned inside EVA-UI `<EvaShell>` with persisted runtime `Original` | `Modern` | `Mono` theme switcher, unobstructed thumbnails and `<video>`/`<img>` viewer, and verified zero-overflow 390px mobile layout.

### Exact Next Task (Unstarted — Ready to Implement Next)
**Host Persistence, Idle `tsnet` Connectivity & TLS Scanner Log Hygiene** (requested during this session from overnight production logs; still unimplemented — `internal/config/config.go` currently defaults to CWD-relative `hostshare.db`, `.hostshare-tsnet`, and `.hostshare-cache/thumbs`):

1. **Version-Independent Persistent Storage (`internal/config`, `cmd/host`, Admin Console):**
   - Resolve permanent OS data directory via `os.UserConfigDir()` (SQLite DB + `tsnet/` machine state) and `os.UserCacheDir()` (regenerable thumbnails) so updating release binaries preserves settings, Argon2id static password hashes, shared folders, watch state, and Tailscale identity.
   - Support `--data-dir` CLI flag and `HOSTSHARING_DATA_DIR` environment variable override for portable installs and tests.
   - Add safe automatic one-time migration from legacy CWD/executable-dir `hostshare.db` / `.hostshare-tsnet` when the permanent data directory is empty/uninitialized (never overwrite existing permanent state), log the resolved data directory at startup, and display it in the Host Admin Console.
2. **Fix Idle Remote Connectivity & `tsnet` Resilience (`internal/transport/tsnet.go`, `internal/api/`):**
   - Diagnose why overnight idle `tsnet` connections stall with `i/o timeout` until a local client connects (inspect lazy cert provisioning, DERP keepalive, `http.Server` timeouts, and transfer slot cleanup).
   - Add a lightweight background `tsnet` health/keepalive loop (`LocalClient.StatusWithoutPeers`) to maintain DERP connectivity and recover from sleep/wake without recreating the node needlessly on config save.
   - Pre-warm/verify the `tsnet` TLS listener and certificate readiness on startup, audit `http.Server` timeouts (`ReadHeaderTimeout`, `IdleTimeout`, no short `WriteTimeout`), and guarantee concurrent-transfer slot release via `defer` even on aborted handshakes/disconnects.
3. **TLS Scanner Log Hygiene (`internal/api/`):**
   - Attach a filtered `http.Server.ErrorLog` wrapper suppressing/downgrading expected internet-scanner TLS handshake spam (`EOF`, `unsupported versions`, `no cipher suite supported`, `doesn't support any of the certificate's signature algorithms`, `first record does not look like a TLS handshake`) while keeping genuine transport/server errors visible and without weakening TLS security.

---

## 2. Key Architectural Decisions & Rejected Approaches

### Locked Decisions
- **Option A Transport Split:** REST + WebSocket (`/api/v1/ws`) for Control Plane; single HTTP Byte-Range endpoint (`/api/v1/files/{id}/content`) with `Accept-Ranges`, `Range`, `If-Range`, and deterministic `ETag` for Data Plane.
- **Pure-Go Single Binary (`CGO_ENABLED=0`):** Pure-Go SQLite (`modernc.org/sqlite` in WAL mode), pure-Go image resizing (`golang.org/x/image`), optional `ffmpeg` on `PATH` for video frame grabs, embedded Vite SPA (`web/embed.go`), Win32 pure-Go system tray (`internal/tray/tray_windows.go`) + `!windows` headless adapter.
- **Strict Admin Isolation:** Host Admin API (`/admin/api/v1/*`) and UI (`web/admin.html`, `web/src/admin/`) run strictly on a separate `127.0.0.1` loopback listener and Vite entrypoint; never mounted on external or `tsnet` listeners.
- **Shared EVA-UI Shell with Media Clarity:** Both Client (`index.html`) and Admin (`admin.html`) wrap their root inside `<EvaShell>` (`original` | `modern` | `mono`) using Vite-native font links (zero `next/font`). Keep thumbnails, `<video>`, and `<img>` completely unobstructed (no scanlines/filters/overlays over media), explicitly override `.eu-shell[data-fui]` button/input sizing for compact controls, and use `overflow-x: clip` (not `hidden`) to preserve `position: sticky` headers and download trays.
- **3-Tier Client Download Strategy (`web/src/client/download/`):**
  1. Chromium secure contexts (`showSaveFilePicker`): resumable `Range` + `If-Range` + `X-HostShare-Transfer-ID` streaming to disk with single-flight locking and `< 150 ms` instant-abort webview fallback.
  2. Non-FSA browsers & non-HTTPS origins (Safari, Firefox, mobile, LAN/Tailscale IP): synchronous native `<a href="...?download=1" download>` streaming (zero `await`s before `a.click()`, zero JS Blob RAM buffering).
  3. Opt-in OPFS staging (`preferResumableFallback`): disabled by default, capped `<= 50 MiB`, synchronous object-URL save with 60s cleanup delay.
- **Dynamic Access Code Continuity:** Rotating dynamic codes only affects new logins; existing sessions and active resumable downloads continue uninterrupted.

### Explicitly Rejected Approaches
- **No Cloudflare Tunnel:** Pluggable transport supports only `direct` (LAN / port-forward / BYO reverse proxy) and embedded `tsnet` (Private Tailnet P2P + optional Tailscale Funnel).
- **No CGo Dependencies:** Banned `mattn/go-sqlite3`, GTK/AppKit tray bindings, or any CGo requirement for core server/storage/media builds.
- **No Wails v3 Desktop Wrapper:** Rejected in favor of the lightweight tray + localhost web Admin Console to preserve ~15–30 MB idle RAM.
- **No Heavy EVA-UI / Next.js Dependencies:** Explicitly banned `eva-all.json`, `eva-post.json` (WebGPU/WGSL), `eva-topo-map` (Three.js), `eva-flow` (`@xyflow/react`), and `next/font`.
- **No Default JS/OPFS Buffering on Non-FSA Browsers:** Previously broke Safari/mobile PDF and multi-GB downloads due to user-gesture expiry and hidden save states.
- **No Mounting `.mkv`/`.avi` in `<video>`:** Always serve as attachment and render a direct-download fallback in `MediaModal`.
- **No Exposing Absolute Host Paths:** Clients only receive opaque file UUIDs and normalized slash-separated `rel_dir` + `root_id`/`root_name`.

---

## 3. Known Bugs, Workarounds & Gotchas

- **Overnight Idle `tsnet` Stalls, Relative State Paths & Scanner Spam:** Active known issue queued as the exact next task (see Section 1). Until fixed, running a new release binary from a different working directory will not see the old `hostshare.db` / `.hostshare-tsnet` unless `--db` and `--tsnet-dir` are passed explicitly.
- **Windows PowerShell ExecutionPolicy (`npm.ps1`):** Default Windows PowerShell blocks `npm.ps1`; invoke `npm.cmd` on Windows PowerShell (standard `npm` works on macOS/Linux/Git Bash).
- **GoReleaser v2 OSS `before.hooks` Format:** Entries in `.goreleaser.yaml` MUST remain plain YAML strings (e.g., `- npm --prefix web run build`); GoReleaser v2 OSS rejects map entries (`cannot unmarshal !!map into string`).
- **GoReleaser Changelog Filtering:** `.goreleaser.yaml` excludes `^chore\(release\):`, `^docs:`, `^test:`, and `^ci:`. Always commit code changes with `feat:`, `fix:`, or `sec:` separately before `chore(release): prepare vX.Y.Z`.
- **Tailscale Funnel Prerequisites & Relay Limits:** Funnel requires MagicDNS + HTTPS enabled and a `"funnel"` `nodeAttrs` rule in the Tailscale ACL policy. Funnel relays traffic through Tailscale servers and may throttle large HD/4K movies compared to Private Tailnet direct WireGuard P2P.
- **Go Race Detector Toolchain:** `go test -race ./...` requires a local C compiler (`gcc` / Xcode CLT / MinGW); normal builds and releases use `CGO_ENABLED=0` and need no C compiler.
- **TypeScript `noUncheckedIndexedAccess`:** Indexed `Record<string, T>` accesses return `T | undefined` under `tsc --noEmit` and must be narrowed safely.
- **Antigravity `browser` Subagent (`webview_browser`):** Does not support `page.evaluate` / `evaluateAll`, and immediately aborts `showSaveFilePicker` in `< 150 ms` (covered by the instant-abort native fallback).

---

## 4. Environment Variables (Names Only)

| Variable | Scope | Purpose |
| :--- | :--- | :--- |
| `TS_AUTHKEY` | Runtime (`cmd/host/main.go`) | Optional Tailscale pre-auth key for unattended `tsnet` startup (otherwise interactive auth URL is shown in console/Admin UI). |
| `XDG_CONFIG_HOME` | Runtime Linux (`internal/autostart/autostart_linux.go`) | Optional XDG config dir override for `.desktop` autostart entry. |
| `CGO_ENABLED` | Build/CI | Set to `0` for strict pure-Go single-binary and cross-platform builds. |
| `GOOS` / `GOARCH` | Build/Cross-compile | Optional Go cross-compilation targets (`windows/amd64`, `darwin/amd64`, `darwin/arm64`, `linux/amd64`, `linux/arm64`). |
| `GITHUB_TOKEN` | GitHub Actions (`.github/workflows/release.yml`) | Automatically injected by GitHub Actions for GoReleaser release publishing. |
| `HOSTSHARING_DATA_DIR` | *Planned (Next Task)* | Optional override for persistent Host data directory once implemented. |

No `.env` files are committed or required for local development or tests.

---

## 5. Global Antigravity Config Audit (`~/.gemini/`)

Read-only inspection of `~/.gemini/` on the source machine confirmed the workspace is self-contained:
- **Global Rules:** None (`~/.gemini/GEMINI.md` and global rule dirs absent). All project rules live in [AGENTS.md](../AGENTS.md).
- **Global Custom Skills:** None. The project's custom skill lives in [.agents/skills/release-prep/SKILL.md](../.agents/skills/release-prep/SKILL.md).
- **Global MCP Servers (`~/.gemini/config/mcp_config.json`):** None configured.
- **Installed General Plugins (`~/.gemini/config/plugins/`):** `github` (`v0.0.18` — optional general-purpose `gh` CLI plugin; not project-specific, so not copied into `.agents/`). Reinstall and sign in via Antigravity Plugins Manager on the new machine if desired for PR/Actions workflows.

---

## 6. Required Toolchain Versions & Verification Commands

### Toolchain Versions
- **Go:** `1.27.5` (`go.mod` targets `go 1.27.5`; CI resolves via `go-version-file: go.mod`)
- **Node.js & npm:** Node `22+` (CI uses Node `22`; verified locally on Node `26.15.1` / npm `11.21.3`)
- **Git:** `2.x`
- **Optional Tools:** C compiler (`gcc` / Xcode CLT / MinGW) for `go test -race ./...`; `ffmpeg` on `PATH` for video frame thumbnails; `goreleaser` v2 for local snapshot archives; `gh` CLI for GitHub workflows.

### Full Verification Suite (Always Build `web/` Before Go Checks)

**macOS / Linux (`bash` / `zsh`):**
```bash
# 1. Frontend (inside web/)
npm --prefix web ci
npm --prefix web test
npm --prefix web run build

# 2. Backend (repo root)
go vet ./...
go test -race ./...
CGO_ENABLED=0 go build ./cmd/host
```

**Windows PowerShell:**
```powershell
# 1. Frontend (inside web/; npm.cmd avoids ExecutionPolicy npm.ps1 blocks)
npm.cmd --prefix web ci
npm.cmd --prefix web test
npm.cmd --prefix web run build

# 2. Backend (repo root)
go vet ./...
go test -race ./...
$env:CGO_ENABLED="0"; go build ./cmd/host; Remove-Item Env:CGO_ENABLED
```

---

## 7. Manual Machine-Transfer Checklist (Not in Git)

1. **GitHub Auth & Git Identity:** Sign in to Git (`git config user.name` / `user.email`, Git Credential Manager or SSH key) and optionally `gh auth login`.
2. **Antigravity Setup:** Sign in to Antigravity on the new PC and optionally enable/sign in to the `github` plugin via Plugins Manager.
3. **Tailscale Account & Node State (Only if migrating a live Host):**
   - Sign in to Tailscale (MagicDNS + HTTPS + `"funnel"` ACL `nodeAttrs` already live in your Tailnet account).
   - Optionally copy your existing `.hostshare-tsnet/tailscaled.state` (keep private, never commit) if you want to retain the exact Tailscale machine identity without re-authenticating; otherwise HostShare will generate a fresh auth link in the Admin Console.
4. **Live Host Data (Only if migrating existing Host state):** Stop HostShare cleanly, then copy `hostshare.db` (plus `-wal`/`-shm` if present) and your shared media directories; thumbnails in `.hostshare-cache/` can be left behind and regenerated automatically.
5. **Toolchain Installs:** Install Go `1.27.5`, Node.js `22+`, Git, and optionally `gcc` (for `-race`) and `ffmpeg` (for video thumbnails).
