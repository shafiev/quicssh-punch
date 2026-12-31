# TODO — quicssh-punch: LuCI settings URL link + metrics fix

Plan: `tasks/plan.md` · Spec: `SPEC.md`

## Phase 1 — cap-metrics
- [x] **T1** — Default service starts with shipped config and passes `-metrics`
  - Files: `packaging/openwrt/files/quicssh-punch.init`, `packaging/openwrt/files/quicssh-punch.config`
  - AC: gate removed (starts with empty topic/peer); `enabled '1'`; command has `-metrics 127.0.0.1:9090`; omitted when metrics empty.
  - Verify: `sh -n` init; stub harness prints command; grep `enabled '1'`.
- [x] **T2** — Metrics HTTP endpoints respond (verify only, no code change expected)
  - Files: `main.go` (read-only)
  - AC: `/metrics` JSON has role/configured_role/nat_type/peer_count/peers; `/peers` JSON array.
  - Verify: build, run `-port 14433 -role A -metrics 127.0.0.1:19090`, curl both; stop process.
- [x] **T3** — LuCI All nodes page reads metrics (verify only, no code change expected)
  - Files: controller lua + `nodes.htm` (read-only)
  - AC: `luac -p` passes; fetch_metrics reads uci metrics addr and GETs /metrics; page shows data.
  - Verify: `luac -p` all luasrc lua; manual check on router page.

- [x] **Checkpoint C1** — metrics path verified (T1–T3); do not start Phase 2 until green.

## Phase 2 — cap-luci-settings-link
- [x] **T4** — Docs link to LuCI settings URL
  - Files: `README.md`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `packaging/openwrt/README.md`
  - AC: `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` as Markdown link in all four.
  - Verify: grep hit in each file.
- [x] **T5** — LuCI UI link to settings URL
  - Files: `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm`
  - AC: anchor href with the absolute URL; existing url() buttons kept.
  - Verify: grep hit; manual page check.
- [x] **T6** — Role selection allows typing a new role, except existing roles (no duplicates)
  - Files: `packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua`
  - AC: new role can be entered/saved; duplicate of existing role rejected; A/B still selectable.
  - Verify: `luac -p`; manual LuCI settings test.

- [x] **Checkpoint C2** — all link/role edits done; `luac -p` passes on all luasrc Lua files; docs grep hits 4 files.

## Phase 3 — release verification
- [x] **T7** — Release check suite + 10.144.0.1 check
  - AC: `go build`, `go vet ./...`, `go test ./...`, `luac -p` all luasrc lua, arm64 cross-build all exit 0; report 10.144.0.1 (no repo matches; ask user before adding).
  - Verify: run commands, record outputs.

- [x] **Checkpoint C3** — all checks green; T1–T7 checked off.

## Open item
- `10.144.0.1` not found in repo (only `10.144.1.1` used); confirm whether anything should change for it.
