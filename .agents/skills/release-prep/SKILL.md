---
name: release-prep
description: >-
  Run the HostShare pre-release verification checklist, update CHANGELOG.md,
  validate GoReleaser snapshot builds, and prepare manual git tag and push
  commands for a new vX.Y.Z release without publishing automatically.
---

# HostShare Release Prep

Use this procedure when preparing a new semantic version (`vX.Y.Z`) of HostShare.

**Hard rules:**
- NEVER run `git tag`, `git push`, or `goreleaser release` (without `--snapshot`) automatically.
- Fix any failing test, build, or hygiene check before preparing release commands.
- Always build `web/` before running Go checks so `web/embed.go` embeds fresh static assets.

## Pre-Release Checklist

### 1. Confirm Target Version & Clean Working Tree
- Confirm the target semver tag (`vX.Y.Z`) with the user.
- Run `git status --short` and verify there are no uncommitted source edits and no tracked/staged runtime artifacts (`*.db*`, `*.sqlite*`, `.hostshare-cache/`, `.hostshare-tsnet/`, `.env*`, compiled binaries, or secrets).

### 2. Run Frontend & Go Verification Suites
Run inside `web/`:
```powershell
npm ci
npm test
npm run build
```

Run from repository root:
```powershell
go vet ./...
go test -race ./...
$env:CGO_ENABLED="0"; go build ./...; Remove-Item Env:CGO_ENABLED
```

### 3. Update `CHANGELOG.md`
- Move items from `## [Unreleased]` into `## [vX.Y.Z] - YYYY-MM-DD` (today's date).
- Leave an empty `## [Unreleased]` section above it for subsequent work.
- Verify entries match actual commits since the previous tag (`git log <prev-tag>..HEAD --oneline`).

### 4. Validate GoReleaser Config & Cross-Platform Builds
If `goreleaser` is installed:
```powershell
goreleaser check
goreleaser release --snapshot --clean
```
Confirm `dist/` produces:
- `hostshare_<ver>_windows_amd64.zip`
- `hostshare_<ver>_darwin_amd64.tar.gz` and `hostshare_<ver>_darwin_arm64.tar.gz`
- `hostshare_<ver>_linux_amd64.tar.gz` and `hostshare_<ver>_linux_arm64.tar.gz`
- `checksums.txt` (SHA-256)

If `goreleaser` is unavailable locally, cross-compile all 5 targets into a temp folder:
```powershell
$targets = @("windows/amd64","darwin/amd64","darwin/arm64","linux/amd64","linux/arm64")
foreach ($t in $targets) {
  $parts = $t.Split("/")
  $ext = if ($parts[0] -eq "windows") { ".exe" } else { "" }
  $env:CGO_ENABLED="0"; $env:GOOS=$parts[0]; $env:GOARCH=$parts[1]
  go build -trimpath -ldflags "-s -w" -o (Join-Path $env:TEMP "hostshare-$($parts[0])-$($parts[1])$ext") ./cmd/host
  if ($LASTEXITCODE -ne 0) { throw "Build failed for $t" }
}
Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
```

### 5. Output Manual Tag & Push Commands
After all checks pass, present the exact commands below (with `vX.Y.Z` filled in) for the user to review and execute manually, triggering `.github/workflows/release.yml`:

```bash
git status
git add CHANGELOG.md
git commit -m "chore(release): prepare vX.Y.Z"
git tag -a vX.Y.Z -m "Release vX.Y.Z"
git push origin main
git push origin vX.Y.Z
```
