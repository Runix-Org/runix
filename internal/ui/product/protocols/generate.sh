#!/bin/sh
set -eu

cd "$(dirname "$0")"
expected_sha256=e2272a3961b8c908c3d7d9426c1f05192ee5afad57008aa4fdd11cfbea49bcfe
actual_sha256=$(sha256sum xx-hotkey-v1.xml | cut -d ' ' -f 1)
if [ "$actual_sha256" != "$expected_sha256" ]; then
	echo "XX hotkey XML does not match the pinned Hyprland source" >&2
	exit 1
fi
activation_sha256=d8418be2d5738d50aff788bef1c7574f33f26659aa045447ff2ef9b78c58fe01
actual_activation_sha256=$(sha256sum xdg-activation-v1.xml | cut -d ' ' -f 1)
if [ "$actual_activation_sha256" != "$activation_sha256" ]; then
	echo "xdg-activation XML does not match the pinned wayland-protocols source" >&2
	exit 1
fi
foreign_sha256=625d83fbb068f48e69e739eafde507f10cdfe7480146f3ac10af9a2ddf551c80
actual_foreign_sha256=$(sha256sum xdg-foreign-unstable-v2.xml | cut -d ' ' -f 1)
if [ "$actual_foreign_sha256" != "$foreign_sha256" ]; then
	echo "xdg-foreign v2 XML does not match the pinned wayland-protocols source" >&2
	exit 1
fi
command -v wayland-scanner >/dev/null 2>&1 || {
	echo "wayland-scanner is required to regenerate protocol bindings" >&2
	exit 1
}
wayland-scanner client-header xdg-foreign-unstable-v2.xml generated/xdg-foreign-unstable-v2-client-protocol.h
wayland-scanner private-code xdg-foreign-unstable-v2.xml generated/xdg-foreign-unstable-v2-protocol.c
wayland-scanner client-header xx-hotkey-v1.xml generated/xx-hotkey-v1-client-protocol.h
wayland-scanner server-header xx-hotkey-v1.xml generated/xx-hotkey-v1-server-protocol.h
wayland-scanner private-code xx-hotkey-v1.xml ../xx-hotkey-v1-protocol.c
wayland-scanner client-header xdg-activation-v1.xml generated/xdg-activation-v1-client-protocol.h
wayland-scanner private-code xdg-activation-v1.xml generated/xdg-activation-v1-protocol.c
