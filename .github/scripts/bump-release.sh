#!/usr/bin/env bash
# Bump the patch release, sync package metadata and cut an Unreleased changelog section.
# Prints the new version on stdout; expects to run from the repository root.
set -euo pipefail

old=$(tr -d ' \r\n' < VERSION)
if ! [[ "$old" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
	echo "invalid VERSION: $old" >&2
	exit 1
fi
new="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))"
printf '%s\n' "$new" > VERSION

# New version uses a new source tag; reset package release and skip the stale hash.
sed -i -E \
	-e "s/^PKG_VERSION:=.*/PKG_VERSION:=${new}/" \
	-e "s/^PKG_RELEASE:=.*/PKG_RELEASE:=1/" \
	-e "s/^PKG_HASH:=.*/PKG_HASH:=skip/" \
	packaging/openwrt/Makefile

# LuCI package keeps its own version, so increment its package release.
luci_makefile=packaging/openwrt/luci-app-quicssh-punch/Makefile
luci_release=$(sed -n 's/^PKG_RELEASE:=//p' "$luci_makefile" | head -n 1)
if ! [[ "$luci_release" =~ ^[0-9]+$ ]]; then
	echo "invalid LuCI PKG_RELEASE: $luci_release" >&2
	exit 1
fi
sed -i -E "s/^PKG_RELEASE:=.*/PKG_RELEASE:=$((luci_release + 1))/" "$luci_makefile"

# Move the Unreleased notes under the new version heading.
if grep -q '^## \[Unreleased\]' CHANGELOG.md; then
	date=$(date -u +%F)
	awk -v ver="$new" -v date="$date" '
		!done && $0 == "## [Unreleased]" {
			print
			print ""
			print "## [" ver "] - " date
			done = 1
			next
		}
		{ print }
	' CHANGELOG.md > CHANGELOG.md.tmp
	mv CHANGELOG.md.tmp CHANGELOG.md
fi

printf '%s\n' "$new"
