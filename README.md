# quicssh-punch
A tool that punches a UDP hole so you can connect to a device over quicssh when you don't have a public IPv4 address.

Written in Go using only the standard library, with no dependencies, and it uses the free ntfy.sh service for rendezvous.

Example:
/usr/local/bin/quicssh-punch -port 44433 -role B -topic punch-fXXXXXXXXXXXXXXXXXX

The `.ssh/config` file:
```
Host openwrt-punch
	HostName 10.144.1.1
	User root
	IdentityFile ~/.ssh/id_rsa
	IdentitiesOnly yes
	BatchMode yes
	ConnectTimeout 30
	ProxyCommand /usr/local/bin/quicssh client --addr 127.0.0.1:44433
```

Then connect to it over standard SSH:
```
ssh openwrt-punch
```

## TUI

Add `-tui` to any run for a live terminal dashboard: peers with their names and
UDP endpoints, own public endpoint, NAT type, relay/rendezvous state and recent log.

Keys: `q` quit, `p` pause/resume punching, `r` toggle relay, `a` add a peer,
`d` remove a peer. Unix terminals take single keys; on Windows keys are
line-buffered, so press Enter after a command.

Each device row shows its role name, UDP endpoint, state, RTT, per-device
RX/TX and last seen. `connected` means real packets are flowing; `online` means
the peer still announces itself on the rendezvous but no packet path is up yet;
`silent`/`waiting` are stale. The header counts devices and how many are online.

## Container image

Published to GitHub Packages as `ghcr.io/shafiev/quicssh-punch` (linux/amd64, linux/arm64):

```sh
docker run -d --network host ghcr.io/shafiev/quicssh-punch:latest \
  -port 44433 -role B -topic punch-fXXXXXXXXXXXXXXXXXX
```

Use `--network host` on Linux: the punch must use the host's NAT mapping.
