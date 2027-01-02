# Changelog

## [Unreleased]

## [1.2.3] - 2027-01-02

## [1.2.2] - 2027-01-02

## [1.2.1] - 2027-01-02

### Added
- Automatic release workflow for pushes to `main`: bumps the patch version (`VERSION`, OpenWrt package metadata, `CHANGELOG.md`), tags `vX.Y.Z`, and attaches the cross-platform executables to a GitHub Release
- L3 VPN/TUN mode (`-vpn`, `-vpn-addr`, `-vpn-routes`, `-vpn-peer`, `-vpn-tun`, `-vpn-mtu`, `-vpn-plain`) over the punched UDP socket
- Optional L2 TAP mode (`-vpn-l2`, `-vpn-bridge`) on Linux/OpenWrt for Ethernet frames, ARP/broadcast/multicast and LAN bridging
- AES-256-GCM encryption keyed from `-secret`; optional unencrypted `-vpn-plain` mode for lower overhead on weak CPUs
- Linux (`/dev/net/tun`), macOS (`utun`) and Windows (Wintun) TUN backends
- OpenWrt UCI/LuCI `mode`, `vpn_addr`, `vpn_routes`, `vpn_peer`, `vpn_l2`, `vpn_bridge`, `vpn_plain` options with VPN enabled by default in the shipped config, plus automatic `qsvpn` firewall zone, forwarding and masquerade rules
- VPN metrics fields (`vpn_enabled`, packet/byte counters, drops) and docs/translations

## [1.2.0] - 2027-01-01

### Added
- `-rendezvous <url>` flag and OpenWrt/LuCI `rendezvous` option to use alternative ntfy-compatible rendezvous servers (default `https://ntfy.sh`), with README guidance for public servers and Russia/China
- Automatic multi-STUN fallback: `-stun` and `-stun2` accept comma-separated lists and default to built-in public STUN servers covering Russia, China and global networks; custom STUN servers override the built-in lists
- LuCI settings fields for rendezvous and custom/empty STUN servers (empty uses the built-in fallback list)
- Docs: alternative STUN server table and Russia/China configuration examples

### Changed
- Removed the duplicate hardcoded "OpenWrt LuCI settings" button from the LuCI All nodes page
- OpenWrt default config leaves STUN options empty so built-in fallback lists are used
- Azerbaijani translations updated (`ntfy serverinin URL-u`) and aligned with GNOME/Chrome terminology

### Fixed
- STUN loop no longer exits on an unresolvable STUN hostname and fails over to the next configured server

## [1.1.0] - 2026-12-31

### Added
- LuCI role field now accepts a custom role name in addition to `A` and `B`, rejecting names with whitespace or longer than 64 characters
- Add the OpenWrt LuCI settings link to the docs and the All nodes page

### Fixed
- Fix OpenWrt metrics startup: default config now sets `enabled '1'` and the init script no longer refuses to start when topic and peer are unset, so the daemon starts with defaults and passes `-metrics` when configured (default `127.0.0.1:9090`)
- Enable `quicssh-punch` at boot in the OpenWrt post-install script so the service and metrics listener return after a reboot
