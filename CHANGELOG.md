# Changelog

## [Unreleased]

## [1.1.0] - 2026-12-31

### Added
- LuCI role field now accepts a custom role name in addition to `A` and `B`, rejecting names with whitespace or longer than 64 characters
- Add the OpenWrt LuCI settings link to the docs and the All nodes page

### Fixed
- Fix OpenWrt metrics startup: default config now sets `enabled '1'` and the init script no longer refuses to start when topic and peer are unset, so the daemon starts with defaults and passes `-metrics` when configured (default `127.0.0.1:9090`)
- Enable `quicssh-punch` at boot in the OpenWrt post-install script so the service and metrics listener return after a reboot
