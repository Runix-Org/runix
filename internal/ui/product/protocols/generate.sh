#!/bin/sh
set -eu

cd "$(dirname "$0")"
expected_sha256=e2272a3961b8c908c3d7d9426c1f05192ee5afad57008aa4fdd11cfbea49bcfe
actual_sha256=$(sha256sum xx-hotkey-v1.xml | cut -d ' ' -f 1)
if [ "$actual_sha256" != "$expected_sha256" ]; then
	echo "XX hotkey XML does not match the pinned Hyprland source" >&2
	exit 1
fi
command -v wayland-scanner >/dev/null 2>&1 || {
    echo "wayland-scanner is required to regenerate XX hotkey bindings" >&2
    exit 1
}
wayland-scanner client-header xx-hotkey-v1.xml generated/xx-hotkey-v1-client-protocol.h
wayland-scanner server-header xx-hotkey-v1.xml generated/xx-hotkey-v1-server-protocol.h
wayland-scanner private-code xx-hotkey-v1.xml ../xx-hotkey-v1-protocol.c
