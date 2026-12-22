# OpenWrt package

Everything the package needs is in this directory:

```
packaging/openwrt/
├── Makefile                      # package recipe (downloads the tag, builds with Go)
├── files/
│   ├── quicssh-punch.init        # procd service, reads /etc/config/quicssh-punch
│   ├── quicssh-server.init       # procd service for the bundled quicssh server
│   └── quicssh-punch.config      # UCI config (disabled by default)
├── quicssh-src/                  # vendored moul/quicssh v1.0.0 source (Apache-2.0)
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
| `/usr/bin/quicssh` | QUIC SSH server, built from the vendored `quicssh-src` |
| `/etc/init.d/quicssh-punch` | procd service, enabled but idle until configured |
| `/etc/init.d/quicssh-server` | procd service for `quicssh server --bind 127.0.0.1:4433`, enabled by the package |
| `/etc/config/quicssh-punch` | UCI config, `enabled '0'` by default |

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

## Bundled quicssh

`quicssh-src/` is upstream `moul.io/quicssh` v1.0.0 (Apache-2.0, see
`quicssh-src/LICENSE`), with its Go dependencies vendored so the package
builds offline with the SDK's Go toolchain. Its `quic-go` v0.7.1 dependency
speaks the QUIC version expected by the existing `quicssh client`; newer
`quic-go` is wire-incompatible. Upstream's startup check
`qtls.ConnectionState not compatible with tls.ConnectionState` panics on
modern Go, so that unused check is disabled in
`quicssh-src/vendor/github.com/lucas-clemente/quic-go/internal/handshake/unsafe.go`.
