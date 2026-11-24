#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
output="$root/data/calculator/calculator.so"
source="$root/internal/calculator/native/bridge.cpp"

for tool in g++ pkg-config strip; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        printf 'calculator native build requires %s; install the C++ compiler, pkg-config, and binutils.\n' "$tool" >&2
        exit 1
    fi
done
if ! pkg-config --exists libqalculate gmp mpfr Qt6Core; then
    printf 'calculator native build requires libqalculate, GMP, MPFR and Qt 6 Core development metadata.\n' >&2
    exit 1
fi
mkdir -p "$(dirname -- "$output")"
tmp="$output.tmp.$$"
trap 'rm -f "$tmp"' EXIT HUP INT TERM
if ! g++ -std=c++17 -O2 -fPIC -fvisibility=hidden -shared \
    $(pkg-config --cflags libqalculate gmp mpfr Qt6Core) "$source" -o "$tmp" \
    $(pkg-config --libs libqalculate gmp mpfr Qt6Core); then
    printf 'calculator native build failed; check that libqalculate headers and library are installed.\n' >&2
    exit 1
fi
strip --strip-unneeded "$tmp"
mv -f "$tmp" "$output"
trap - EXIT HUP INT TERM
printf 'Prepared %s\n' "$output"
