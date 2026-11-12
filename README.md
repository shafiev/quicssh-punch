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

## Container image

Published to GitHub Packages as `ghcr.io/shafiev/quicssh-punch` (linux/amd64, linux/arm64):

```sh
docker run -d --network host ghcr.io/shafiev/quicssh-punch:latest \
  -port 44433 -role B -topic punch-fXXXXXXXXXXXXXXXXXX
```

Use `--network host` on Linux: the punch must use the host's NAT mapping.
