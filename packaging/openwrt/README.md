# OpenWrt package

Everything the package needs is in this directory:

```
packaging/openwrt/
├── Makefile                      # package recipe (downloads the tag, builds with Go)
├── files/
│   ├── quicssh-punch.init        # procd service, reads /etc/config/quicssh-punch
│   ├── quicssh-server.init       # procd service for the bundled quicssh server
│   └── quicssh-punch.config      # UCI config (enabled by default)
├── quicssh-src/                  # vendored tsuna/quicssh v1.4.0 source (Apache-2.0)
└── luci-app-quicssh-punch/       # optional LuCI web interface
    ├── Makefile
    ├── luasrc/controller/quicssh_punch.lua
    └── luasrc/model/cbi/quicssh_punch.lua
```

## Where to put it

In a buildroot or the `packages` feed, copy this directory to:

```
feeds/packages/net/quicssh-punch/
```

then enable it:

```sh
./scripts/feeds update -a
./scripts/feeds install -a
make menuconfig     # Network -> quicssh-punch
make package/quicssh-punch/compile V=s
```

The resulting `.apk` (OpenWrt 25.12+ uses the apk package manager) is under
`bin/packages/<arch>/base/` (or `packages/`).
It installs:

| File | Purpose |
|---|---|
| `/usr/bin/quicssh-punch` | the relay (statically linked) |
| `/usr/bin/quicssh` | QUIC SSH proxy, built from the vendored `quicssh-src` |
| `/etc/init.d/quicssh-punch` | procd service, enabled by default, reads `/etc/config/quicssh-punch` |
| `/etc/init.d/quicssh-server` | procd service for `quicssh server --bind 127.0.0.1:4433 --sshdaddr 127.0.0.1:22`, enabled by the package |
| `/etc/quicssh/server.crt`, `/etc/quicssh/server.key` | self-signed TLS cert/key generated on first start (via `px5g`, or `openssl` if present) |
| `/etc/config/quicssh-punch` | UCI config, `enabled '1'` by default with metrics on `127.0.0.1:9090` |

The package also adds **Services → quicssh-punch → All nodes** in LuCI. The
page reads the local `/metrics` JSON endpoint (configured by the UCI `metrics`
option, default `127.0.0.1:9090`) and lists every known node with state,
endpoint, RTT, RX/TX counters and last-seen ages. The init script passes all
UCI options (`topic`, `rendezvous`, `stun`, `stun2`, `relay`, `secret`,
`metrics`, `target`, `peer`) to `quicssh-punch`. `stun`/`stun2` accept
comma-separated servers; leave them empty to use the built-in public fallback
list, or set your own `host:port` entries. Configure the role and connection on the
[LuCI settings page](https://10.144.1.1/cgi-bin/luci/admin/services/quicssh_punch/settings);
the role field accepts a custom role name in addition to `A` and `B`.

## Configure on the router

Install the `.apk` (`apk add --allow-untrusted ./quicssh-punch-*.apk` or
`apk add ./quicssh-punch-*.apk`), then configure the relay. The packaged
`quicssh-server` is already enabled and listening on `127.0.0.1:4433`, so point
the relay target there:

```
uci set quicssh-punch.main.enabled='1'
uci set quicssh-punch.main.role='A'
uci set quicssh-punch.main.topic='punch-<random>'
uci set quicssh-punch.main.target='127.0.0.1:4433'
uci commit quicssh-punch
/etc/init.d/quicssh-punch enable
/etc/init.d/quicssh-punch start
```

The same package works for the client side: leave `target` empty and set
`role 'B'`.

The bundled client is the same `quicssh` binary. It must pin the server
certificate generated on the router:

```sh
ssh root@ROUTER 'cat /etc/quicssh/server.crt' > ~/.ssh/quicssh-server.crt
```

Then use it in `~/.ssh/config`:

```
Host openwrt-punch
    ProxyCommand /usr/local/bin/quicssh client --addr 127.0.0.1:44433 --servercert ~/.ssh/quicssh-server.crt --no-passthrough
```

The old `moul/quicssh` client is not wire-compatible with this server; update
the workstation client too. `--no-passthrough` keeps `scp`/`rsync`/`sftp` on the
QUIC relay instead of bypassing it to direct TCP.

Working example with a local `quicssh-punch` relay on port `44433` and the
router passwordless SSH config installed:

```sh
quicssh-punch -port 44433 -role B -topic 'punch-<random>' -metrics 127.0.0.1:9090
ssh root@ROUTER 'cat /etc/quicssh/server.crt' > ~/.ssh/quicssh-server.crt
ssh -p 44433 \
  -o 'ProxyCommand=quicssh client --addr %h:%p --servercert ~/.ssh/quicssh-server.crt --no-passthrough' \
  root@127.0.0.1 'echo ok'
```

## Bundled quicssh

`quicssh-src/` is upstream
[`tsuna/quicssh`](https://github.com/tsuna/quicssh) v1.4.0 (Apache-2.0, see
`quicssh-src/LICENSE`), with its Go dependencies vendored so the package builds
offline with the SDK's Go toolchain. Its `go.mod` `go` directive was lowered
from `1.27.0` to `1.26.0` so OpenWrt 25.12's Go 1.26 SDK can build it; no Go
source was changed.

The package starts `quicssh server` loopback-only on `127.0.0.1:4433`,
proxying to Dropbear on `127.0.0.1:22`. On first start it generates a
self-signed certificate at `/etc/quicssh/server.crt` (key mode `0600`) using
`px5g` (present on standard OpenWrt images) or `openssl`; if neither is
available it falls back to `--insecure`. Connect with a `quicssh` client from
the same upstream release using `--servercert`, or `--insecure` only for a
quick test.
