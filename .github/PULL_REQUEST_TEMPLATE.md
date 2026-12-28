## Summary
- What changed and why:
- Related issue (if any): Closes #

## Scope
- [ ] Backend (Go / `cmd/host`, `internal/*`)
- [ ] Client UI (`web/src/client/*`)
- [ ] Host Admin UI (`web/src/admin/*` — EVA-UI)
- [ ] CI / Release / Docs

## Verification Checklist
- [ ] Frontend tests and build pass in `web/` (`npm test`, `npm run build`)
- [ ] Go verification passes (`go vet ./...`, `go test -race ./...`, `CGO_ENABLED=0 go build ./...`)
- [ ] No CGo dependencies or banned packages introduced (per `AGENTS.md`)
- [ ] EVA-UI styles remain strictly scoped to `.eu-shell` with zero bleed into Client routes
- [ ] Admin routes (`/admin`, `/admin/api/v1/*`) remain strictly bound to loopback (`127.0.0.1` / `::1`)
- [ ] No local databases, thumbnail caches, `tsnet` state files, or secrets included in the diff
