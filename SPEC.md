# SPEC — quicssh-punch: LuCI settings URL link + metrics fix

Status: **agreed (pending implementation)**
Date: 2026-12-31
Source request: add `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` as a link/role selection for new roles, and check/fix why the metrics feature doesn't run.

## Phase 0 — capability map

The request bundles several independently testable capabilities. Proposed map (module ids, dependency direction, build order):

| Cap id | Description | Module ids (files) | Dependency direction | Build order |
|---|---|---|---|---|
| `cap-metrics` | Make the metrics feature run end-to-end: the procd service starts with `-metrics <addr>`, the Go daemon serves `/metrics` + `/peers`, and the LuCI "All nodes" page displays the data. | `main.go`, `main_test.go` (verification only, no change expected), `packaging/openwrt/files/quicssh-punch.init`, `packaging/openwrt/files/quicssh-punch.config`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/controller/quicssh_punch.lua` | none (independent) | 1 |
| `cap-luci-settings-link` | Add the LuCI settings URL `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` as a link (for "new roles", i.e. where the role selection lives), and make the role selection allow typing a new role, except existing roles (no duplicates). | `README.md`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua` | none (independent) | 2 |

Build order: `cap-metrics` (1), then `cap-luci-settings-link` (2).

## 1. Objective

1. Add the URL `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` as a link in both the repo docs (README.md, docs/DEPLOY.md, docs/DEPLOY.ru.md) and the LuCI app UI (nodes.htm, cbi model) for "new roles" (the role selection lives on that LuCI settings page; the in-app Settings link already uses `url('admin/services/quicssh_punch/settings')`).
2. Make the metrics feature run: with the service enabled via the procd init and its UCI config, the daemon must be started with `-metrics <addr>` (the Go side already supports this), and the LuCI "All nodes" page must be able to read the metrics JSON.

## 2. Commands

From the project root:

- Build: `go build -o quicssh-punch .`
- Vet: `go vet ./...`
- Test: `go test ./...`
- Single test: `go test -run TestParseSTUN .`
- Lua syntax check: `luac -p <file>` (luac 5.1)
- Cross build (OpenWrt arm64, from AGENTS.md): `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o quicssh-punch-linux-arm64 .`

## 3. Project structure

- Flat Go package: `main.go`, `main_test.go` (pure unit tests, no network/fixtures needed). Module `quicssh-punch`, go 1.21, stdlib only.
- `packaging/openwrt/files/quicssh-punch.init` — procd init (reads UCI via `config_get <var> <section> <option> [<default>]`).
- `packaging/openwrt/files/quicssh-punch.config` — default UCI config (`config quicssh-punch 'main'`).
- `packaging/openwrt/luci-app-quicssh-punch/` — LuCI app: `Makefile`, `luasrc/controller/quicssh_punch.lua`, `luasrc/model/cbi/quicssh_punch.lua`, `luasrc/view/quicssh_punch/{nodes.htm,lang.htm}`, `po/{az,ru}/quicssh-punch.po`.
- `configurations_examples/openwrt-quicssh-punch`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `README.md`.

## 4. Code style

- Go: stdlib only; no new dependencies; flat package; `log` for logging; keep diffs minimal.
- Shell (init): POSIX sh, OpenWrt rc.common idioms (`config_get`, `procd_append_param`).
- Lua (LuCI app): existing idioms (`m:section`, `s:option`, `url()`, `translate()`, `pcdata()`).

## 5. Testing strategy

- `go vet ./...`, `go build`, `go test ./...` (must pass).
- `luac -p` on every Lua file changed.
- Go metrics verified manually: run with `-port <p> -role A -metrics 127.0.0.1:<m>` and `curl http://127.0.0.1:<m>/metrics` and `/peers`.
- Init script verified by inspection against UCI semantics (config_get argument order confirmed: `config_get <variable> <section> <option> [<default>]`).

## 6. Boundaries

- Never revert or overwrite work you did not write; check `git status` before touching files; keep unrelated files exactly as found.
- Never commit, push, tag, or publish unless asked.
- Never install a new dependency or paid service unless required.
- Keep secrets out of output, artifacts, and committed files.
- Claim a result only after running the check that proves it.
- No extra features beyond the two capabilities.

## Module specs (dependency order)

### Cap 1: `cap-metrics` (build order 1)

Files: `packaging/openwrt/files/quicssh-punch.init`, `packaging/openwrt/files/quicssh-punch.config`, (verification-only: `main.go`, `main_test.go`, LuCI controller).

Behavior required:
- The procd init must pass `-metrics <addr>` to the binary when the `metrics` UCI option is set (this pass-through already exists and is correct).
- The daemon must actually start with `-metrics`: the init's "no topic or peer" gate is removed/relaxed (the instance now starts even with no topic and no peer), and the default config defaults `enabled` to `'1'`; with the `metrics` option set, the binary is started with `-metrics <addr>`.
- The Go side already works: with `-metrics 127.0.0.1:19090` the binary serves `/metrics` and `/peers` (verified locally).
- The LuCI "All nodes" page (`action_nodes` → `fetch_metrics`) reads the UCi `quicssh-punch`/`main`/`metrics` address and fetches `GET /metrics`; it must show data when the daemon is running.

Open questions for this cap: (a) **Answered: yes** — relax/remove the "no topic or peer" gate so the service can start with defaults; (b) **Answered: yes** — default config `enabled` to `'1'`.

### Cap 2: `cap-luci-settings-link` (build order 2)

Files: `README.md`, `docs/DEPLOY.md`, `docs/DEPLOY.ru.md`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/view/quicssh_punch/nodes.htm`, `packaging/openwrt/luci-app-quicssh-punch/luasrc/model/cbi/quicssh_punch.lua`.

Behavior required: the URL `https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings` must be added as a link in both the repo docs (README.md, docs/DEPLOY.md, docs/DEPLOY.ru.md) and the LuCI app UI (nodes.htm, cbi model). The LuCI app's own Settings link already resolves to the same page via `url('admin/services/quicssh_punch/settings')`. The role selection (dropbox/ListValue on the settings page) must allow typing a new role, except existing roles (no duplicates).

Open questions for this cap: (a) answered: both (docs + LuCI UI). (b) **Answered: the dropbox should allow typing a new role, except existing roles (no duplicates).**

## Assumptions / open questions (to confirm)

1. Where the settings URL link goes: **answered — both** (docs + LuCI UI).
2. **Answered: yes** — relax the "no topic or peer" gate so the service (and metrics) can start with defaults.
3. **Answered: yes** — default config `enabled` to `'1'`.
4. **Answered: the dropbox should allow typing a new role, except existing roles (no duplicates).**
