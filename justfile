# Show available development commands.
default:
    @just --list

# Prepare the pinned development tools and Go dependencies after cloning.
setup:
    mise trust mise.toml
    mise exec -- go mod download

# Format Go sources in place with pinned gofumpt.
fmt:
    GOFLAGS="-tags=devtools" golangci-lint fmt ./...

# Reject non-gofumpt formatting without changing sources; print a diff.
fmt-check:
    GOFLAGS="-tags=devtools" golangci-lint fmt --diff ./...

# Run Go's static checks.
vet: native-payload
    GOFLAGS="-tags=devtools" go vet ./...

# Run pinned linters and format checks without changing source or module files.
lint: native-payload
    GOFLAGS="-tags=devtools" golangci-lint run ./...

# Apply supported linter fixes; source files may change.
lint-fix: native-payload
    GOFLAGS="-tags=devtools" golangci-lint run --fix ./...

# Run all project tests.
test: native-payload
    GOFLAGS="-tags=devtools" go test ./...

# Check module files without rewriting go.mod or go.sum.
mod-check:
    go mod tidy -diff

# Prepare embedded language catalogs, compressed QML and notices, and the calculator bridge.
native-payload:
    go run -tags=generate_assets ./scripts/prepare-assets.go
    ./scripts/prepare-calculator.sh

# Build with development tools and debug information.
build-debug: native-payload
    GOFLAGS="-tags=devtools" go build .

# Build the stripped product without development tools.
build: native-payload
    go build -tags='' -ldflags="-s -w" .

# Optimize native and application code for size; shorten Go source paths.
build-release: native-payload
    CGO_CFLAGS="-Os -ffunction-sections -fdata-sections -flto=auto" \
    CGO_CXXFLAGS="-Os -ffunction-sections -fdata-sections -flto=auto" \
    CGO_LDFLAGS="-Wl,--gc-sections -flto=auto -fwhole-program" \
    go build -tags='' -ldflags="-s -w" \
        -gcflags="all='-trimpath=$(go env GOMODCACHE)=>mod;$(go env GOROOT)=>go'" \
        -gcflags="runix/...=-l '-trimpath=$PWD=>runix'" .

# Install the ordinary product, desktop entry and icon.
install: build _install

# Install the size-optimized product, desktop entry and icon.
install-release: build-release _install

_install:
    #!/bin/sh
    set -eu
    install -Dm755 runix "$HOME/.config/bin/runix"
    install -Dm644 data/runix.desktop "$HOME/.local/share/applications/runix.desktop"
    install -Dm644 data/branding/runix.svg "$HOME/.local/share/icons/hicolor/scalable/apps/runix.svg"
    # Standalone SVG does not inherit the application's theme foreground.
    sed 's/currentColor/#168D7D/g' data/branding/runix.svg > "$HOME/.local/share/icons/hicolor/scalable/apps/runix.svg"
    awk '
        /^Exec=/ {
            path = ENVIRON["HOME"] "/.config/bin/runix"
            printf "Exec=\""
            for (i = 1; i <= length(path); i++) {
                c = substr(path, i, 1)
                if (c == "\\") printf "\\\\\\\\"
                else if (c == "\"" || c == "$" || c == "`") printf "\\\\%s", c
                else if (c == "%") printf "%%%%"
                else printf "%s", c
            }
            print "\""
            next
        }
        { print }
    ' data/runix.desktop > "$HOME/.local/share/applications/runix.desktop"

# Run the CLI, forwarding arguments.
run *args: native-payload
    GOFLAGS="-tags=devtools" go run . {{args}}

# Run the checks required before committing; never rewrite source files.
precommit: lint test build-debug
