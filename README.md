# HostShare

HostShare is a lightweight, self-hosted file sharing and media streaming app for sharing movies, photos, and files directly from your computer to friends. No cloud storage or account signup is required—your files are only available while the HostShare app is running on your machine, and friends just open a link in any desktop or mobile web browser.

## Highlights

- **Single portable binary** — Pure-Go executable with the web interface built in (no external runtime or database server to install).
- **Browser-only for friends** — Works on desktop and mobile browsers with zero software to install on the client side.
- **In-browser streaming** — Stream videos (with instant seeking) and browse image previews right in the browser, with optional video thumbnails via `ffmpeg`.
- **Auto-pause & auto-resume** — If you restart or take your computer offline, friends' video streams and downloads pause cleanly and pick up right where they left off once you're back online.
- **1-way file requests** — Friends can send short requests for movies or files you haven't shared yet, right into your Host inbox.
- **Evangelion UI Host Console** — A localhost-only admin dashboard (`original`, `modern`, and `mono` themes) for managing folders, access codes, bandwidth caps, active sessions, and an instant kill switch.

---

## Quick Start: Running as a Host

### 1. Download & Launch

1. Download the latest release for your OS from the **GitHub Releases** page and extract the archive:
   - **Windows (`amd64`):** `hostshare_<version>_windows_amd64.zip` → run `hostshare.exe`
   - **macOS (`amd64` / `arm64`):** `hostshare_<version>_darwin_<arch>.tar.gz` → run `./hostshare`
   - **Linux (`amd64` / `arm64`):** `hostshare_<version>_linux_<arch>.tar.gz` → run `./hostshare`
2. *(Optional)* Verify your download against `checksums.txt` (SHA-256).
3. Open a terminal **inside the extracted folder** (the one containing `hostshare.exe` or `hostshare`) and launch HostShare. You can start it with no arguments, or pass folders and network options upfront.

> [!IMPORTANT]
> The source code repository (the folder with `go.mod`, `cmd/`, and `web/`) does **not** contain a ready-to-run program. Either download a release as shown above, or [build it from source](#building-from-source-developers) first.

**Windows (PowerShell):**

```powershell
# Go to the folder you extracted (adjust the path/version to match yours)
cd "$HOME\Downloads\hostshare_<version>_windows_amd64"

# Quick start (Admin Console at http://127.0.0.1:8081)
.\hostshare.exe

# Example: share a folder on your local network (LAN)
.\hostshare.exe --addr 0.0.0.0:8080 --share "D:\Movies"
```

You can also just double-click `hostshare.exe` in File Explorer. Windows SmartScreen may warn about an unrecognized app the first time; choose **More info → Run anyway** if you trust the download.

**macOS / Linux (Terminal):**

```bash
cd ~/Downloads/hostshare_<version>_<os>_<arch>
chmod +x hostshare   # only needed if it isn't already executable

# Quick start (Admin Console at http://127.0.0.1:8081)
./hostshare

# Example: share a folder on your local network (LAN)
./hostshare --addr 0.0.0.0:8080 --share "/path/to/Movies"
```

> **Tip:** HostShare saves its database (`hostshare.db`) and thumbnail cache (`.hostshare-cache/`) in the folder you launch it from. Always start it from the same folder so your settings and shared folders are remembered.

- **System tray (Windows):** Launching `hostshare.exe` adds a HostShare icon to the Windows system tray (pass `--headless` to disable the tray). Double-click the icon or right-click it for **Open Host Console**, **Start on OS Login**, **Go Offline / Come Online**, and **Quit**.
- **macOS & Linux:** HostShare runs cleanly from the terminal without GUI dependencies and is controlled from the localhost Host Console in your browser.
- **Start on OS Login:** Toggle **Start on OS Login** from the Windows tray menu or under **TELEMETRY & LIMITS → START HOSTSHARE ON OS LOGIN** in the Host Console (registers a per-user startup entry on Windows, macOS, or Linux).
- **Video thumbnails (optional):** If `ffmpeg` is installed on your `PATH` (or passed via `--ffmpeg`), HostShare automatically generates single-frame video thumbnails. Without `ffmpeg`, it uses sidecar poster images (`<name>.jpg|.png|.webp` or `poster.jpg`) or clean metadata cards.

### 2. Open the Host Console

Open **[http://127.0.0.1:8081](http://127.0.0.1:8081)** in a browser on the Host machine. For security, the Evangelion UI Host Console only listens on `127.0.0.1:8081` (configurable with `--admin-addr`, loopback only) and is never reachable from the internet or your LAN.

From the Host Console, you can:

- **Add shared folders:** Open the **SHARED FOLDERS** tab, enter a local folder path (and an optional display label), and click **ADD FOLDER**. HostShare watches your shared folders automatically, so adding or removing files updates friends' galleries live.
- **Set your Host Domain Name & upload cap:** Open **TELEMETRY & LIMITS** to customize your **HOST DOMAIN / WORKSPACE IDENTITY** (default: `my-host`), set an optional **UPLOAD CAP (MB/S)** (`0` = unlimited, with quick `5`, `15`, and `50 MB/S` presets), and cap **MAX STREAMS** if desired, then click **APPLY DIRECTIVE**.

### 3. Set Access & Passwords

Open the **ACCESS & SECURITY** tab (or set `--auth-mode` at launch) to choose how friends sign in:

| Mode | How it works |
| :--- | :--- |
| **`open`** *(default)* | Friends pick any username (used for watched progress and file requests)—no password required. |
| **`static`** | Friends enter a username plus a shared password you choose. Stored securely as an Argon2id hash (never plaintext). |
| **`dynamic`** | Friends enter a username plus a rotating access code (`XXXX-XXXX-XXXX`) with a selectable TTL (`15M`, `1H`, or `24H`) and live countdown timer. Click **ROTATE NOW** anytime to generate a new code. |

> **Good to know:** Rotating a `dynamic` access code **will not** kick friends off or interrupt active streams and resumable downloads—only new logins require the updated code.

### 4. Connect Friends (Network Modes)

Open the **NETWORK / TRANSPORT** tab to choose how friends reach your Host, then click **COPY URL** under **RESOLVED PUBLIC ENDPOINT** to share your link.

- **Built-in Tailscale (`tsnet`)** — Easiest for sharing over the internet without router configuration. HostShare includes an embedded Tailscale node (state stored in `.hostshare-tsnet`). When you switch to **TAILSCALE TSNET** and click **APPLY TRANSPORT**, open the **Tailscale Node Login** link shown in the console (or supply `--tsnet-auth-key` / `TS_AUTHKEY`) to approve the node:
  - **Private Tailnet (Funnel off):** Best for full-speed, uncapped peer-to-peer HD/4K movie streaming with friends on your Tailnet.
  - **Tailscale Funnel (toggle on, or `--tsnet-funnel`):** Generates a public HTTPS (`*.ts.net`) link that friends can open directly in any browser without installing Tailscale. *Note:* Funnel routes traffic through Tailscale relay servers, which imposes bandwidth limits on large HD/4K movie streams.
- **Direct / Reverse Proxy (`direct`, default)** — Best for home Wi-Fi/LAN sharing, router port forwarding, or running behind Caddy, Nginx, or a VPS tunnel:
  - For LAN sharing, start HostShare with `--addr 0.0.0.0:8080` so other devices on your network can reach `http://<your-lan-ip>:8080`.
  - Behind a reverse proxy, set **PUBLIC URL OVERRIDE** (`--public-url`, e.g., `https://media.example.com`) and list your proxy in **TRUSTED PROXY CIDRS** (`--trusted-proxy`, default `127.0.0.1/32`).

### 5. Manage Requests & Go Offline

- **1-way file requests:** Check the **REQUEST INBOX** tab to read file requests sent by friends, filter by status, and mark each one **FULFILL** or **DISMISS**.
- **Kill switch (Go Offline):** Click **GO OFFLINE** in the Host Console header (or in the Windows tray menu) to shut down the external listener immediately. HostShare notifies connected browsers so active streams and downloads pause cleanly, while keeping `http://127.0.0.1:8081` open so you can click **COME ONLINE** anytime.

---

## Quick Start: Connecting as a Client (For Friends)

1. Open the link your Host shared with you in any desktop or mobile web browser.
2. Enter a **Username** (plus the **Host Password** or **Dynamic Access Code** if prompted) and click **Connect to Host**.
3. **Browse & sort:** Filter files by name or sort your gallery by **Date**, **Size**, **Watched**, or **Random** (use **Shuffle** to re-roll the order). Watched badges and video timestamps are saved per username.
4. **Stream or download:** Click any video or image to play or preview it right in the browser, or click **Download** to save any file to your device.
5. **Request a file:** Click **Request a File** in the top bar to send a 1-way message (up to 280 characters) asking the Host to share something new.
6. **Automatic pause & resume:** If the Host restarts or goes offline, HostShare pauses your video playback and active downloads with a **Host Offline — Download Paused** notice and automatically resumes from the exact saved timestamp or byte offset once the Host comes back online (mobile browsers may show a **Tap to Resume** button for video).

*Browser download note:* Desktop Chrome and Edge stream resumable downloads straight to disk using the File System Access API, while Safari, Firefox, and mobile browsers automatically fall back to browser-staged resumable downloads (with a save prompt on completion) or standard browser downloads if storage space is limited.

---

## Security & Privacy at a Glance

- **Read-only file sharing:** Clients can never modify, upload, or delete files, and every request is strictly jailed inside your approved shared folders (path traversal and escaping symlinks are blocked).
- **Isolated `127.0.0.1` Admin Console:** The Host Console and Admin API only accept direct loopback connections and reject proxied or forwarded requests.
- **Ephemeral by design:** Your library is only online while HostShare is running—quit the app or hit **GO OFFLINE** and access stops immediately.
- **Access control & visibility:** Supports Argon2id static passwords, rotating dynamic codes, per-IP login rate limiting, instant 1-click session revocation (**REVOKE**), and a persistent **Security & Transfer Audit Log** in the Host Console.

---

## Troubleshooting

**`'./hostshare' is not recognized as the name of a cmdlet...`** (or `command not found`)

There's no HostShare program in the folder your terminal is in. This usually happens when you run the command from the **source code folder** instead of an extracted release folder. To fix it, do one of the following:

1. Download and extract a release (see [Download & Launch](#1-download--launch)), `cd` into that folder, and run `.\hostshare.exe` (Windows) or `./hostshare` (macOS/Linux).
2. Or build it yourself from the source folder (see [Building from Source](#building-from-source-developers)), which creates `hostshare.exe` / `hostshare`, and then run it from that folder.

To check what's in your current folder, run `dir` (Windows) or `ls` (macOS/Linux) and confirm you see `hostshare.exe` or `hostshare`.

---

## Building from Source (Developers)

<details>
<summary><strong>Show build instructions</strong></summary>

### Prerequisites

- **Go** (version matching `go.mod`)
- **Node.js 22+** and `npm`

### Build the Single Binary

Build the web frontend first so Go embeds the compiled static assets from `web/dist/`:

```bash
# 1. Install frontend dependencies and build the embedded UI
cd web
npm ci
npm run build
cd ..

# 2. Build the pure-Go single binary (macOS / Linux)
CGO_ENABLED=0 go build -o hostshare ./cmd/host
```

On Windows (PowerShell):

```powershell
Set-Location web
npm ci
npm run build
Set-Location ..

$env:CGO_ENABLED="0"; go build -o hostshare.exe ./cmd/host; Remove-Item Env:CGO_ENABLED

# 3. Run it from the same folder
.\hostshare.exe
```

### Run the Test Suite

```bash
# Frontend tests (from web/)
cd web && npm test && cd ..

# Backend static checks and race-detected tests (from repo root)
go vet ./...
go test -race ./...
```

</details>

---

## License & Credits

- Released under the [MIT License](LICENSE).
- Host Admin Console UI built with [Evangelion UI (EVA-UI)](https://www.ff.bio/).
- Embedded Private Tailnet and Funnel networking powered by [Tailscale `tsnet`](https://tailscale.com/).
