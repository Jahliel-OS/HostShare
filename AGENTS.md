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
- **Evangelion UI (EVA-UI) Shared Shell (`web/src/components/evangelion/`):**
  - Installed individually via shadcn registry (`"@eva": "https://www.ff.bio/r/eva-{name}.json"`). Adapt `fonts.ts` for Vite with **zero `next/font` imports**; load Mincho/display/monospace/Geist fonts via `index.html` and `admin.html`.
  - Both Client UI and Host Admin Console wrap their root in `<EvaShell>` with persisted runtime theme switching (`original`, `modern`, `mono`) scoped to `.eu-shell`.
  - When styling custom controls inside `.eu-shell[data-fui]` (`modern` / `mono`), explicitly size compact buttons/inputs (overriding the 40px `.eu-btn` default) and use `overflow-x: clip` (not `hidden`) to preserve `position: sticky` headers and trays.
- **Client UI (`web/src/client/` — `index.html`):** Responsive desktop/mobile EVA-UI browser with hierarchical folder navigation (breadcrumbs + URL query sync + cross-folder search), natural alphabetical (A–Z/Z–A) + Date/Size/Watched/Random sorting, unobstructed thumbnails and `<video>`/`<img>` viewer (zero scanlines/filters over media), 1-way file request modal, and automatic pause/resume on Host disconnect/reconnect.
- **Host Admin Panel (`web/src/admin/` — `admin.html`, Localhost Only):** Strictly isolated on the `127.0.0.1` listener with its own Vite entrypoint and `admin.css`; never share Admin routes, Admin API clients, or `admin.css` with `web/src/client/`.

## 3. Transport & Packet Design (Option A)

- **Control Plane (HTTP JSON + WebSocket):**
  - REST JSON under `/api/v1/...` and WebSocket at `/api/v1/ws` (Client); Host Admin API lives on a separate `127.0.0.1` listener under `/admin/api/v1/...`.
  - Handles Host online/offline heartbeats, catalog version updates, auth sessions, client watched status, and 1-way Client-to-Host file requests.
- **Data Plane (HTTP Byte-Range Streaming):**
  - Single endpoint (`/api/v1/files/{id}/content`) supporting `?download=1` / `?intent=download` (forced attachment) and `?intent=stream` (inline preview for browser-playable media only).
  - MUST support `Accept-Ranges: bytes`, `Range` (`206 Partial Content`, `416 Range Not Satisfiable`), `If-Range`, a **deterministic `ETag`** (derived from file ID, byte size, and mtime/content fingerprint), `X-Content-Type-Options: nosniff`, and RFC 6266 + RFC 5987 dual `Content-Disposition` (`filename="<ascii>"; filename*=UTF-8''<encoded>`).
  - **Container Playability:** Never allowlist non-browser-playable video containers (`.mkv` / `video/x-matroska`, `.avi`) for `inline` serving or mount them in `<video>`; render a direct-download fallback instead.
  - **Transfer Audit Deduplication:** Never log `HEAD`, `304`/`416`, or tiny browser probes (`bytes=0-1`, `bytes=0-1445`). Classify inline playback as `stream` and forced downloads/attachments as `download`, deduplicated per `(session, file, event_type)` via a bounded sliding window plus `X-HostShare-Transfer-ID`.
- **Client Auto-Pause & Auto-Resume Contract:**
  - **Video Streaming (all browsers):** Persist `currentTime` + `ETag`; pause on WS disconnect/stall; seek and resume via `Range` on reconnect (provide tap-to-resume fallback when Safari/mobile blocks unmuted autoplay).
  - **Resumable Downloads (3-tier storage adapter in `web/src/client/download/`):**
    1. **Chromium secure contexts (`showSaveFilePicker`):** Stream `Range` + `If-Range` + `X-HostShare-Transfer-ID` chunks straight to disk with strict single-flight per `fileId` (`AbortController`, generation counter for WS reconnect races, disabled progress state on Download buttons, and download tray layered above modals). Respect genuine human picker cancellations (`AbortError` >= 150 ms), but fall back cleanly to native streaming if a restricted webview/headless browser immediately aborts `< 150 ms`.
    2. **Non-FSA browsers & non-HTTPS origins (Safari, Firefox, mobile, LAN/Tailscale IP):** Default to synchronous native `<a href="...?download=1" download>` streaming (zero `await`s before `a.click()`, zero JS RAM/Blob buffering) with double-click debounce and an offline retry action.
    3. **Opt-in OPFS staging (`preferResumableFallback`):** Disabled by default and strictly capped (<= 50 MiB + quota headroom); pre-create the object URL in `finish()` so Save triggers `a.click()` synchronously, with a 60s cleanup delay before revoking/deleting the OPFS temp file.
  - **Mutation Safety:** If `If-Range` does not match on reconnect (`200 OK` / new `ETag`), discard stale partial bytes, notify the user, and offer restart from byte 0.

## 4. Network, Security & Access Seams

- **NAT / Internet Access (`internal/transport`):** Pluggable `Transport` interface supporting `direct` (LAN / port-forward / BYO reverse proxy) and embedded `tsnet` (Private Tailnet P2P + optional Tailscale Funnel HTTPS `*.ts.net`). Do NOT add Cloudflare Tunnel.
- **Proxy Trust:** Ignore `X-Forwarded-*` headers by default; honor them ONLY when requests originate from explicitly configured trusted proxy CIDRs or an active built-in tunnel adapter.
- **Strict Admin Isolation:** The Host Admin UI and `/admin/api/v1/*` MUST run strictly on a separate `127.0.0.1` loopback listener, completely isolated from the external client `Transport` listener. Never mount admin routes on external or `tsnet` listeners.
- **Filesystem Root Jail & Hierarchical Indexing:** Every shared-folder browse, recursive `fsnotify` watch, thumbnail, and file-stream request MUST canonicalize paths (`filepath.Clean` + symlink resolution) and verify containment inside an approved shared root. Store normalized slash-separated `rel_dir` + `root_id`/`root_name` metadata without ever exposing absolute host OS paths to clients, and serve content/thumbnails strictly by opaque UUID.
- **Identity & Auth Seam:** Client usernames scope watched state and file requests. Host defines a custom domain name with `open`, `static` (Argon2id), or `dynamic` (rotating code that MUST NOT disconnect active sessions or resumable downloads) access modes.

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
│   ├── transport/                  # Pluggable Transport (direct + embedded Tailscale tsnet)
│   └── tunnel/                     # Proxy trust CIDR helpers & legacy TunnelProvider seam
└── web/
    ├── embed.go                    # //go:embed dist/* bridge for Go single binary
    ├── index.html / admin.html     # Separate Client & Admin Vite shells + EVA-UI font links
    ├── package.json                # React 19+, @types/react >= 19.2.10, Vite, test runner
    ├── components.json             # shadcn config with "@eva" registry
    └── src/
        ├── client/                 # Public responsive EVA-UI Client (isolated from admin/*)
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
4. **Bundle, Media & Route Isolation:** Keep Client (`web/src/client/`, `index.html`) and Admin (`web/src/admin/`, `admin.html`, `admin.css`, `127.0.0.1` listener) routes, APIs, and entry stylesheets strictly separated; never place heavy visual filters/scanlines over thumbnails, `<video>`, or `<img>` viewer content.
5. **Deterministic Tests:** Backend unit/integration tests use temp dirs and in-memory/temp SQLite DBs (`t.TempDir()`), never touching real user folders or OS startup registries.
6. **Milestone Discipline:** Implement only the active milestone's scope. Do not introduce speculative features or rewrite completed seams without justification.

## 7. Exact Verification Commands

Run every applicable check from the repository root (or `web/` for frontend scripts) and fix all failures before declaring a milestone done.

### Backend (Go)
```bash
# Race-detected unit & integration tests (requires CGo-capable toolchain locally)
go test -race ./...

# Verify strict pure-Go single-binary build
# macOS / Linux (bash/zsh):
CGO_ENABLED=0 go build ./cmd/host
# Windows PowerShell:
# $env:CGO_ENABLED="0"; go build ./cmd/host; Remove-Item Env:CGO_ENABLED
```

### Frontend (TypeScript / React / Vite — run inside `web/`)
```bash
# macOS / Linux (and Git Bash):
npm run build
npm test
# Windows PowerShell with restricted ExecutionPolicy (avoids blocked npm.ps1):
# npm.cmd run build; npm.cmd test
```

### Interactive Visual & End-to-End Verification
- Run `/browser` against the live running Host binary to verify:
  - **Client UI:** Desktop (`1280px`) and mobile (`390px`, zero horizontal overflow) EVA-UI layouts, persisted theme switching (`original` / `modern` / `mono`), nested folder breadcrumbs and cross-folder search, natural alphabetical sorting (`Episode 2` < `Episode 10`) plus Date/Size/Watched/Random, unobstructed thumbnails/media modal, `<video>` Byte-Range seeking (`?intent=stream`), `.mkv` direct-download modal fallback (zero `<video>` probes), first-click downloads (`?download=1`) with zero duplicate chunk loops, 1-way file request submission, and disconnect/reconnect auto-pause & auto-resume.
  - **Host Admin UI (isolated `127.0.0.1` listener):** Strict localhost isolation (no Admin routes/styles in Client), runtime theme switching (`original` / `modern` / `mono`), Vite-loaded typography, keyboard navigation, deduplicated `STREAM` vs `DOWNLOAD` Audit Log rows, and real edge-case Host data (long filenames, 0-byte files, and high-digit transfer stats).
