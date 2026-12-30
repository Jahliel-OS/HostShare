---
name: ship
description: >-
  Verifies, audits, commits, and pushes HostSharing changes to GitHub following
  AGENTS.md. Use when shipping, verifying and pushing, or committing and pushing
  changes. Do not use for version tagging, CHANGELOG.md updates, or GoReleaser
  runs (use release-prep instead), or for implementing new code fixes.
---

# Ship HostSharing Changes

Run this fail-fast workflow to verify, audit, commit, and push verified changes on the active branch without tagging or releasing.

## 1. Pre-Flight Git Check

Run from the repository root:

```bash
git status --short
git branch --show-current
git remote -v
```

Confirm:
- There are pending changes to ship.
- `HEAD` is on a named branch (not detached).
- An `origin` remote is configured.

If there are no changes or `HEAD` is detached, stop and report.

## 2. Fail-Fast Verification Gate

Run every check below in order. **If any check fails, stop immediately**—do not stage, commit, or push, and do not implement new code fixes under `/ship`.

### Frontend (`web/`)

Run from the repository root using `--prefix web` (or inside `web/`):

- **macOS / Linux / Git Bash:**
  ```bash
  npm --prefix web test
  npm --prefix web run build
  ```
- **Windows PowerShell** (avoids ExecutionPolicy blocks on `npm.ps1`):
  ```powershell
  npm.cmd --prefix web test
  npm.cmd --prefix web run build
  ```

### Backend (repository root)

- **macOS / Linux / Git Bash:**
  ```bash
  go vet ./...
  go test -race ./...
  CGO_ENABLED=0 go build ./...
  ```
- **Windows PowerShell:**
  ```powershell
  go vet ./...
  go test -race ./...
  $env:CGO_ENABLED="0"; go build ./...; Remove-Item Env:CGO_ENABLED
  ```

## 3. Sensitive & Local Artifact Audit

Inspect `git status --short` and `git diff` (including untracked files before staging) and block if any of the following appear:

- SQLite databases or journals: `*.db`, `*.sqlite*`, `*-wal`, `*-shm`
- Tailscale state or keys: `.hostshare-tsnet/`, `tailscaled.state`, `TS_AUTHKEY`
- Cached thumbnails or media/preview cache directories
- Environment files: `.env*`
- Dependencies or compiled binaries: `node_modules/`, `*.exe`, or stray build outputs
- Hardcoded passwords, API tokens, personal IP addresses, or absolute local machine paths

If any matching file or secret is found, **stop immediately** and report it to the user.

## 4. Stage, Commit & Push

1. Stage only verified source, test, and documentation files explicitly (avoid blind `git add -A` when unrelated untracked files exist).
2. Review the staged summary:
   ```bash
   git diff --cached --stat
   ```
3. Commit using a conventional commit prefix (`feat:`, `fix:`, `refactor:`, `docs:`, `chore:`):
   ```bash
   git commit -m "<type>: <concise summary>"
   ```
4. Push to the active branch:
   ```bash
   git push
   ```

**Guardrails:**
- Never pass `--force` or `--no-verify`.
- Never create or push version tags (`vX.Y.Z`)—use `release-prep` for releases.

## 5. Report Result

- **On success:** Report verification pass status, commit hash (`git rev-parse --short HEAD`), commit message, and pushed branch.
- **On failure/block:** Report the exact gate that halted the run and the failing command or flagged artifact.
