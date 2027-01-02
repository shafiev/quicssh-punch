# AGENTS.md

## Commands

- Build: `go build -o quicssh-punch .`
- Vet: `go vet ./...`
- Test: `go test ./...` — pure unit tests, no network/fixtures needed; single test: `go test -run TestParseSTUN .`

## Layout

- Single flat Go package: all code in `main.go`, tests in `main_test.go`. No subpackages.
- Module `quicssh-punch` (go.mod, go 1.21). Zero external dependencies — stdlib only.

## Running

- `-port` and `-role` are required (fatal otherwise).
- `-role A` = server mode (needs `-target <host:port>`); `-role B` = client mode (no `-target`).
- Flags: `-topic` (rendezvous topic on the ntfy server), `-rendezvous` (ntfy server base URL, default https://ntfy.sh),
  `-peer` (static peer, skips rendezvous, testing),
  `-stun`/`-stun2` (comma-separated lists, built-in public fallback), `-relay`, `-secret`, `-metrics` (HTTP JSON at `/metrics`),
  `-tui` (interactive dashboard; q quit, p pause, r relay, a/d peers).

## Gotchas

- One UDP socket per side carries both the STUN/punch and the QUIC relay traffic — the punched
  NAT mapping is the one QUIC uses. Don't split the socket.
- `punchMagic` is `PUN0`, or the first 4 bytes of SHA-256 of `-secret`. Always pass `-secret` to
  derive it (rendezvous auth + punch obfuscation).
- Direct punch falls back to `-relay` after ~2 min of peer silence; warn at >2 min silence.
- ntfy.sh free tier rate limits (250 msgs/day/IP, 60 req/5min) — rendezvous polls every
  20 s, publishes endpoint changes at most every 15 min plus an hourly heartbeat, honours
  `Retry-After` on 429.

## CI / release

- `.github/workflows/go.yml`: `vet -> test -> build` (OpenWrt arches + desktop matrix) on pushes/PRs.
  Every push to `main` runs `auto-release`: `.github/scripts/bump-release.sh` bumps the patch
  `VERSION`, syncs OpenWrt package metadata and `CHANGELOG.md`, commits
  `chore(release): X.Y.Z [skip ci]`, tags `vX.Y.Z`, and attaches the built binaries to a GitHub
  Release. Manual `v*` tags still run the tag-only release/container jobs. Requires Actions
  `contents: write` permission on the repository (and branch protection must allow the bot push).
- OpenWrt packaging lives in `packaging/openwrt/`; cross-build with
  `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o quicssh-punch-linux-arm64 .`
- Docker needs `--network host` on Linux (uses host NAT mapping).

## References

- `README.md` — usage/flags and `.ssh/config` ProxyCommand setup.
- `docs/DEPLOY.md` — deployment (systemd/OpenWrt/Docker/macOS/Windows).
