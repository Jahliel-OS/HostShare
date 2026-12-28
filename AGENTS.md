# AGENTS.md

Operating contract for AI coding agents and human contributors working on this self-hosted, open-source Host-to-Client file sharing and media streaming application.

## 1. Product Model & Core Invariants

- **Ephemeral Host Availability:** Files are only accessible while the Host binary is running. No cloud storage or central server is required.
- **Responsive Browser Client:** Friends access shared media and files from desktop or mobile web browsers without installing native software.
- **Minimal Host Footprint:** Target ~15–30 MB idle RAM in the system tray with low background CPU usage.
- **Clean Day-1 Seams:** Auth hardening, TLS, and remote tunnels land in Milestone 4, but middleware, interfaces, and trust boundaries exist from Milestone 1.

## 2. Locked Tech Stack

### Backend (Go Single Binary)
- **Language & Build:** Go (single static-friendly binary, release builds MUST pass `CGO_ENABLED=0`).
- **Database:** Pure-Go SQLite via `modernc.org/sqlite` (WAL mode, explicit migrations, no CGo SQLite drivers).
- **Frontend Embedding:** Embedded production SPA via `//go:embed` in `web/embed.go`.
- **Thumbnails:**
  - **Images (JPEG, PNG, GIF, WebP):** Pure-Go decoding/resizing (`image/*`, `golang.org/x/image`), lazy on-demand generation with bounded worker concurrency (default 2 workers), cached on disk keyed by file `ETag`.
  - **Videos:** Check embedded cover art / sidecar poster (`<name>.jpg|.png|.webp`, `poster.jpg`) first. If absent and `ffmpeg` is auto-detected on `PATH` (or configured path), run a bounded, low-priority single-frame grab and cache it. If `ffmpeg` is unavailable, gracefully return a metadata fallback (no hard errors).
- **Host Integration:** Lightweight OS system tray adapter + OS startup-toggle adapter behind build-tagged interfaces (`internal/tray`, `internal/autostart`), plus a `--headless` CLI flag for servers and CI.

### Frontend (TypeScript + React + Vite)
- **Core:** TypeScript (`strict: true`), **React 19+** (`@types/react >= 19.2.10` required for `@ui-sdk/react` and `@ui-sdk/core` compatibility), Vite.
- **Client UI (`web/src/client/`):** Responsive desktop/mobile file grid, in-browser video/image streaming, client-side sorting (Date, Size, Watched, Random), 1-way file request box, and automatic pause/resume on Host disconnect/reconnect.
- **Host Admin Panel (`web/src/admin/` — Localhost Only):**
  - Styled with **Evangelion UI (EVA-UI)** via shadcn registry (`"@eva": "https://www.ff.bio/r/eva-{name}.json"`).
  - MUST be wrapped strictly inside `<EvaShell theme="original">` with a runtime theme switcher (`original`, `modern`, `mono`) so styles remain scoped to `.eu-shell` and **never leak** into the Client UI.
  - Adapt `components/evangelion/fonts.ts` for Vite: **zero `next/font` imports**; load Mincho/display/monospace fonts via standard CSS / `index.html` and bind CSS variables (e.g., `--eva-mincho`).
  - Install EVA-UI components **individually** via shadcn CLI (start with 1–2 lightweight components such as `eva-stat-tile` and `eva-table` to verify typography and layout first).

## 3. Transport & Packet Design (Option A)

- **Control Plane (HTTP JSON + WebSocket):**
  - REST JSON under `/api/v1/...` and WebSocket at `/api/v1/ws` (Client) and `/api/v1/admin/ws` (Localhost Admin).
  - Handles Host online/offline heartbeats, catalog version updates, auth sessions, client watched status, and 1-way Client-to-Host file requests.
- **Data Plane (HTTP Byte-Range Streaming):**
  - Single endpoint pattern (`/api/v1/files/{id}/content`) serving both in-browser `<video>`/`<img>` streaming and resumable downloads.
  - MUST support `Accept-Ranges: bytes`, `Range` (`206 Partial Content`, `416 Range Not Satisfiable`), `If-Range`, and a **deterministic `ETag`** (derived from file ID, byte size, and mtime/content fingerprint) so mid-transfer file edits invalidate stale resumes safely.
- **Client Auto-Pause & Auto-Resume Contract:**
  - **Video Streaming (all browsers):** Persist `currentTime` + `ETag`; pause on WS disconnect/stall; seek and resume via `Range` on reconnect (provide tap-to-resume fallback when Safari/mobile blocks unmuted autoplay).
  - **Resumable Downloads (3-tier storage adapter in `web/src/client/download/`):**
    1. **Chromium desktop:** File System Access API (`showSaveFilePicker`) streaming `Range` + `If-Range` chunks straight to disk.
    2. **Safari 15.2+, Firefox 111+, mobile:** OPFS staging via Web Worker (`FileSystemSyncAccessHandle`), gated by `navigator.storage.estimate()` quota check. On completion, export to Downloads (with a **"Ready — Tap to Save"** fallback button if user-gesture policies block auto-save) and immediately delete the OPFS temp file.
    3. **Quota exceeded / unsupported browser:** Fall back cleanly to native `<a download>` with a concise UI notice and a one-click retry banner if the Host disconnects.
  - **Mutation Safety:** If `If-Range` does not match on reconnect (`200 OK` / new `ETag`), discard stale partial bytes, notify the user, and offer restart from byte 0.

## 4. Network, Security & Access Seams

- **NAT / Internet Access (M4 Target, Day-1 Seam):** Pluggable `TunnelProvider` interface + reverse-proxy ready HTTP server (LAN/direct out of the box; M4 adds Tailscale Funnel / Cloudflare Tunnel / BYO reverse proxy).
- **Proxy Trust:** Ignore `X-Forwarded-*` headers by default; honor them ONLY when requests originate from explicitly configured trusted proxy CIDRs or an active built-in tunnel adapter.
- **Strict Admin Isolation:** `/admin` and `/api/v1/admin/*` MUST only accept direct loopback connections (`127.0.0.1` / `::1`) without forwarded headers, guarded by a per-launch local admin token/cookie. Never expose admin routes over LAN or tunnels.
- **Filesystem Root Jail:** Every shared-folder browse, thumbnail, and file-stream request MUST canonicalize paths (`filepath.Clean` + symlink resolution) and verify containment inside an approved shared root. Reject path traversal and escaping symlinks.
- **Identity & Auth Seam:** Client usernames scope watched state and file requests. Host defines a custom "domain" name (workspace identity/slug) with optional `none` / `static` / `dynamic` (expiring/rotatable) password protection via an `Authenticator` interface.

## 5. Repository Folder Structure

```text
/
├── AGENTS.md                       # This contract
├── go.mod / go.sum                 # Pure-Go module definition
├── cmd/host/                       # Main binary entrypoint, CLI flags, wiring, graceful shutdown
├── internal/
│   ├── config/                     # Persistent Host settings & defaults
│   ├── store/                      # Pure-Go SQLite (modernc.org/sqlite), schema migrations, repos
│   ├── catalog/                    # Folder scanner, file indexing, root-jail checks, deterministic ETag
│   ├── thumbs/                     # Pure-Go image resizer, optional ffmpeg grabber, disk cache
│   ├── api/                        # HTTP router, Range/If-Range handler, WS hub, admin API
│   ├── auth/                       # Sessions, client usernames, Host password gate (M4 hardened)
│   ├── tray/                       # Lightweight OS tray icon + headless no-op adapter
│   ├── autostart/                  # OS startup toggle (Windows/macOS/Linux build-tagged)
│   └── tunnel/                     # Pluggable TunnelProvider interface & proxy trust helpers
└── web/
    ├── embed.go                    # //go:embed dist/* bridge for Go single binary
    ├── index.html                  # App shell + Vite-native EVA-UI font links
    ├── package.json                # React 19+, @types/react >= 19.2.10, Vite, test runner
    ├── components.json             # shadcn config with "@eva" registry
    └── src/
        ├── client/                 # Public responsive Client UI (isolated from .eu-shell)
        │   └── download/           # 3-tier download engine (fsa, opfs-worker, native, manager)
        ├── admin/                  # Localhost-only Host Admin UI inside <EvaShell>
        ├── components/evangelion/  # Individually added EVA-UI components + Vite fonts.ts
        └── shared/                 # Typed Option A REST/WS client and shared DTOs
```

## 6. Coding Conventions & Vibecoding Safety Rules

1. **Small, Focused Files:** Keep source files concise (target <= 300 lines) with a single clear responsibility. Split large handlers, hooks, or components early rather than letting god-files accumulate.
2. **Explicit Error Handling:**
   - **Go:** Never discard errors (`_ = ...`) except documented cleanup (e.g., `defer f.Close()` on read-only handles). Wrap errors with `fmt.Errorf("op: %w", err)` and map domain errors cleanly to typed JSON error responses (`{"error":{"code":"...","message":"..."}}`).
   - **TypeScript:** Keep `strict: true`, ban `any` (use `unknown` + narrowing), handle network/WS/quota failures explicitly with user-visible recovery states.
3. **No Unapproved Dependencies:**
   - Do NOT add new Go modules, npm packages, or shadcn/EVA components without explicit user approval.
   - **Explicitly Banned:**
     - Any CGo-requiring Go package for core server/storage/media paths.
     - `eva-all.json`, `eva-post.json` (WebGPU/WGSL), `eva-topo-map` (Three.js), and `eva-flow` (`@xyflow/react`).
     - Next.js-specific packages or `next/font` imports in `web/`.
4. **Style & State Isolation:** Never import EVA-UI stylesheets or `.eu-shell` wrappers into `web/src/client/`. Keep Client and Admin routes strictly separated.
5. **Deterministic Tests:** Backend unit/integration tests use temp dirs and in-memory/temp SQLite DBs (`t.TempDir()`), never touching real user folders or OS startup registries.
6. **Milestone Discipline:** Implement only the active milestone's scope. Do not introduce speculative features or rewrite completed seams without justification.

## 7. Exact Verification Commands

Run every applicable check from the repository root (or `web/` for frontend scripts) and fix all failures before declaring a milestone done.

### Backend (Go)
```powershell
# Race-detected unit & integration tests (requires CGo-capable toolchain when -race is enabled;
# also verify pure-Go compilation below)
go test -race ./...

# Verify strict pure-Go single-binary build (Windows PowerShell)
$env:CGO_ENABLED="0"; go build ./cmd/host; Remove-Item Env:CGO_ENABLED
```

### Frontend (TypeScript / React / Vite — run inside `web/`)
```powershell
npm run build
npm test
```

### Interactive Visual & End-to-End Verification
- Run `/browser` against the live running Host binary to verify:
  - **Client UI:** Desktop and mobile viewport layouts, file grid thumbnails/fallback cards, client-side sorting (Date, Size, Watched, Random), `<video>` Byte-Range seeking, 1-way file request submission, and disconnect/reconnect auto-pause & auto-resume.
  - **Host Admin UI (`/admin`):** `<EvaShell>` isolation (zero bleed into Client routes), runtime theme switching (`original` / `modern` / `mono`), Vite-loaded typography, keyboard navigation, and real edge-case Host data (long filenames, 0-byte files, and high-digit transfer stats).
