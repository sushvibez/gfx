#!/usr/bin/env bash
# Run a package's tests as js/wasm in a headless browser with WebGPU.
# Usage: scripts/web-test.sh [package] [test flags...]
#   scripts/web-test.sh ./gpu -test.run TestWeb -test.v
#   scripts/web-test.sh ./gpu                       # every test of the package
#   (cd examples && ../scripts/web-test.sh ./triangle)   # a package of the examples module
#
# The package (default ./gpu) is relative to the current directory, which
# must be inside the module it belongs to. The test binary is built with
# `GOOS=js GOARCH=wasm go test -c` into build/webtest/ and run by
# internal/webtest (see the comment at its top): a local server on
# 127.0.0.1, headless Chrome or Edge with a throwaway profile under
# build/webtest/, output and exit status posted back by the page. The
# script exits with the tests' status (124 timeout, 125 no browser, 126 no
# WebGPU adapter). Test flags take the -test. prefix, as for any test
# binary run by hand.
#
# Tests run on the program's main goroutine, so they may block on promises
# (readback, popErrorScope). The browser has no file system: tests that
# read files see errors. Files tagged `//go:build js` hold the tests that
# need the browser; they skip where navigator.gpu is missing.
#
# Environment:
#   GFX_WEB_TIMEOUT        bound on the run (default 3m)
#   GFX_WEB_BROWSER        browser executable (default: Chrome, then Edge)
#   GFX_WEB_BROWSER_FLAGS  extra browser flags, e.g. --enable-unsafe-swiftshader
#
# Not part of scripts/check.sh: it needs a browser and a GPU.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PKG="${1:-./gpu}"
[ $# -gt 0 ] && shift
OUT="$ROOT/build/webtest"
mkdir -p "$OUT"
NAME="$(basename "$(cd "$PKG" && pwd)")"
WASM="$OUT/$NAME.test.wasm"

GOOS=js GOARCH=wasm go test -c -o "$WASM" "$PKG"
[ -f "$WASM" ] || { echo "web-test: $PKG has no tests" >&2; exit 1; }
# Built into build/webtest and run from there: `go run` would put the
# server in %TEMP%, where some machines' application control blocks it.
EXE="$OUT/webtest"
case "$(go env GOOS)" in windows) EXE="$EXE.exe" ;; esac
(cd "$ROOT" && go build -o "$EXE" ./internal/webtest)
exec "$EXE" -wasm "$WASM" -timeout "${GFX_WEB_TIMEOUT:-3m}" -- "$@"
