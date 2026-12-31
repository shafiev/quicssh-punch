# Plan — quicssh-punch: LuCI settings URL link + metrics fix

Reference: `SPEC.md` (status: agreed).
Scope note (10.144.0.1): `grep -rn "10\.144\.0\.1" .` finds **no occurrences** in the repo; only `10.144.1.1` is used (README `HostName`, DEPLOY examples, `configurations_examples/openwrt-quicssh-punch`, SPEC URL). Task T7 records this and asks whether `10.144.0.1` should be added anywhere — nothing is invented here.

## Dependency graph

Components (module ids):

| Id | Component | Files |
|---|---|---|
| `config` | Default UCI config | `packaging/openwrt/files/quicssh-punch.config` |
| `init` | procd init script (reads UCI, builds command) | `packaging/openwrt/files/quicssh-punch.init` |
| `daemon` | Go daemon: `-metrics` → HTTP `/metrics`, `/peers` | `main.go`, `main_test.go` (verify only; works already) |
| `controller` | LuCI controller: entries, `action_nodes` → `fetch_metrics` | `packaging/openwrt/luci-app-quicssh-punch/luasrc/controller/quicssh_punch.lua` |
| `view` | LuCI "All nodes" page template | `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm` |
| `cbi` | LuCI settings form, role option | `packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua` |
| `docs` | Documentation | `README.md`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `packaging/openwrt/README.md` |

Edges (dependency direction):

```
config ──(config_get in start_instance)──▶ init
config ──(fetch_metrics reads uci metrics)──▶ controller
init ──(procd command: -port -role … -metrics)──▶ daemon
controller ──(HTTP GET /metrics via nixio)──▶ daemon
controller ──(renders summary/peers/metrics_error)──▶ view
cbi ──(writes role to UCI)──▶ config
docs, view (link), cbi (role) are independent of the metrics path
```

Build order: Phase 1 (`cap-metrics`: T1–T3), then Phase 2 (`cap-luci-settings-link`: T4–T6), then Phase 3 (T7 release verification).

## Tasks

### Phase 1 — `cap-metrics`

#### T1 — Default service starts with the shipped config and passes `-metrics`
- Files: `packaging/openwrt/files/quicssh-punch.init`, `packaging/openwrt/files/quicssh-punch.config`.
- Vertical path: UCI config → procd command.
- Change:
  - `quicssh-punch.init`: remove the `[ -n "$topic" ] || [ -n "$peer" ] || { logger …; return 0; }` gate in `start_instance` (lines 24–27) so an enabled instance always starts.
  - `quicssh-punch.config`: `option enabled '0'` → `option enabled '1'`.
  - `-metrics` pass-through (line 38) already exists and stays as is; default `metrics '127.0.0.1:9090'` is already in the config.
- Acceptance criteria:
  - With the default config (empty topic and peer), `start_instance main` opens a procd instance instead of returning early.
  - The built command contains `-metrics 127.0.0.1:9090`; `-metrics` is omitted only when the UCI `metrics` option is empty.
- Verification:
  - `sh -n packaging/openwrt/files/quicssh-punch.init` exits 0.
  - Stub harness: source the init with stubbed `config_get_bool`, `config_get`, `procd_open_instance`, `procd_set_param`, `procd_append_param`, `procd_close_instance`, `logger`, call `start_instance main`, and assert the captured command includes `-port 44433 -role A -metrics 127.0.0.1:9090` and no `not starting` log.
  - `grep -n "enabled '1'" packaging/openwrt/files/quicssh-punch.config`.

#### T2 — Metrics HTTP endpoints respond (verification only; no code change expected)
- Files: `main.go` (read-only).
- Vertical path: daemon `-metrics` → HTTP JSON endpoints.
- Acceptance criteria:
  - `GET /metrics` returns JSON containing `role`, `configured_role`, `nat_type`, `peer_count`, `peers`.
  - `GET /peers` returns a JSON array (`[]` when no peers).
- Verification:
  - `go build -o /tmp/opencode/qsp .`
  - Run `/tmp/opencode/qsp -port 14433 -role A -metrics 127.0.0.1:19090 &`, then `curl -s http://127.0.0.1:19090/metrics` and `curl -s http://127.0.0.1:19090/peers`; both HTTP 200.
  - Stop the test process afterwards (`pkill -f "qsp -port 14433"` or PID kill).

#### T3 — LuCI "All nodes" page reads the metrics endpoint (verification only; no code change expected)
- Files: `packaging/openwrt/luci-app-quicssh-punch/luasrc/controller/quicssh_punch.lua`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm` (read-only).
- Vertical path: `action_nodes` → `fetch_metrics` → `GET /metrics` → rendered `nodes.htm`.
- Acceptance criteria:
  - `luac -p` passes on the controller (and all Lua files under `luasrc/`).
  - `fetch_metrics` reads `quicssh-punch`/`main`/`metrics` and gets HTTP 200 JSON from the running daemon; the view shows the metrics error only when unreachable.
- Verification:
  - `for f in $(find packaging/openwrt/luci-app-quicssh-punch/luasrc -name '*.lua'); do luac -p "$f" || exit 1; done`
  - Manual on router: open `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/nodes` with the service running; expect status/peers tables instead of "Metrics server unavailable".

**Checkpoint C1 (after T1–T3, before Phase 2):** T1 stub harness and T2 curls pass; metrics path verified end-to-end. Do not proceed to Phase 2 until C1 is green.

### Phase 2 — `cap-luci-settings-link`

#### T4 — Docs link to the LuCI settings URL
- Files: `README.md`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `packaging/openwrt/README.md`.
- Change: add the link `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` (Markdown link) in each doc near the SSH / OpenWrt / LuCI sections.
- Acceptance criteria:
  - The exact URL appears as a Markdown link in all four docs; docs render cleanly.
- Verification:
  - `grep -n "10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings" README.md docs/DEPLOY.md docs/DEPLOY.ru.md packaging/openwrt/README.md` shows a hit in each file.

#### T5 — LuCI UI link to the settings URL
- Files: `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm`.
- Change: add an anchor with the absolute URL `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` (keep the existing `url(...)` Settings/Refresh buttons).
- Acceptance criteria:
  - `nodes.htm` contains an `<a>` with `href="https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings"` and renders in LuCI.
- Verification:
  - `grep -n "10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings" packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm`
  - Manual check of the rendered page.

#### T6 — Role selection allows typing a new role, except existing roles (no duplicates)
- Files: `packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua`.
- Change: the role option (currently `ListValue` with values `A` = Server (A), `B` = Client (B)) must allow a user to type a new role name in addition to existing roles, while rejecting duplicates of existing roles (existing = any role already present, e.g. A, B, or previously added custom roles).
- Acceptance criteria:
  - A new role name can be entered and saved to UCI `role`.
  - Selecting/entering an existing role as a new role is rejected (no duplicates); existing roles A and B remain selectable.
- Verification:
  - `luac -p packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua`
  - Manual test on the LuCI settings page: saved new role persists; duplicate rejected.

**Checkpoint C2 (after T4–T6):** all link/role edits done; `luac -p` passes on every Lua file under `packaging/openwrt/luci-app-quicssh-punch/luasrc/`; docs grep hits all four files.

### Phase 3 — Release verification

#### T7 — Release check suite + 10.144.0.1 check
- Files: all touched files (read-only checks).
- Steps:
  1. `go build -o /tmp/opencode/quicssh-punch .`
  2. `go vet ./...`
  3. `go test ./...`
  4. `luac -p` on every `.lua` file under `packaging/openwrt/luci-app-quicssh-punch/luasrc/`
  5. Cross build: `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /tmp/opencode/quicssh-punch-linux-arm64 .`
  6. `grep -rn "10\.144\.0\.1" . --exclude-dir=.git` → expect no matches; report to user and ask whether `10.144.0.1` should be added anywhere (do not invent changes).
- Acceptance criteria: commands 1–5 exit 0 (CI parity: `go vet`, `go test`, cross-build matrix); 10.144.0.1 finding reported.
- Verification: run the commands and record the outputs in the task notes.

**Checkpoint C3 (final):** T1–T7 checked off in `tasks/todo.md`; all checks green; no source changes beyond T1/T4/T5/T6 (plus none expected for T2/T3).

## Checkpoints summary

| Checkpoint | When | Gate |
|---|---|---|
| C1 | after T1–T3 (Phase 1) | metrics path: init stub harness + Go endpoints + Lua syntax |
| C2 | after T4–T6 (Phase 2) | docs links present, UI link present, role change works, `luac -p` passes |
| C3 | after T7 (Phase 3) | `go build`, `go vet`, `go test`, `luac -p`, arm64 cross-build all pass |

## Open item for user
- `10.144.0.1` is not referenced anywhere in the repo; confirm whether any file should change for it (currently only `10.144.1.1` is used).
