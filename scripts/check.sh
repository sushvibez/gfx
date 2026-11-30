#!/usr/bin/env bash
# The full verification sweep: format, build+vet for every platform,
# all tests, and headless screenshot smoke. CI runs this; so should you.
set -euo pipefail
# GFX_TEST_FLAGS adds flags to every go test and go run below, e.g.
# GFX_TEST_FLAGS=-ldflags=-s on a Windows machine whose application-control
# policy blocks some freshly linked test binaries (a stripped build is a
# different binary and gets through).
TF="${GFX_TEST_FLAGS:-}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

echo "== gofmt"
unformatted=$(gofmt -l . | grep -v '^build/' || true)
if [ -n "$unformatted" ]; then echo "needs gofmt:"; echo "$unformatted"; exit 1; fi

# The framework is one module; examples/ is a second one (so the root
# module carries no demo-only dependencies) that replaces the root with ../.
MODULES=". examples"
for target in "linux amd64" "windows amd64" "js wasm"; do
  set -- $target
  echo "== build+vet GOOS=$1"
  for m in $MODULES; do
    (cd "$m" && GOOS=$1 GOARCH=$2 go build ./... && GOOS=$1 GOARCH=$2 go vet ./...)
  done
done

echo "== layering"
go test $TF -count=1 ./internal/layering/...

echo "== gml diagnostics"
# Strict validation (roadmap UI-28) over the parity corpus and the clean
# fixture: any finding fails the sweep with its file, line and column.
go run $TF ./script/cmd/gmlcheck script/gml/testdata/parity script/cmd/gmlcheck/testdata/valid

echo "== tests"
# The output is filtered but the result is not: piping go test straight
# into grep threw its exit status away, and a failing package went
# unnoticed in the sweep for days.
failed=""
for m in $MODULES; do
  if out=$( (cd "$m" && go test $TF -count=1 -timeout 300s ./...) 2>&1 ); then :; else failed="$failed $m"; fi
  echo "$out" | grep -v 'no test files' || true
done
if [ -n "$failed" ]; then echo "FAILED tests in:$failed"; exit 1; fi

echo "== headless screenshot smoke"
if [ -f "build/wgpu/libwgpu_native.so" ] || [ -f "build/wgpu/wgpu_native.dll" ] || [ -n "${GFX_WGPU_LIB:-}" ]; then
  tmp=$(mktemp -d)
  (cd examples && go run $TF ./settings -screenshot "$tmp/settings.png" >/dev/null)
  (cd examples && go run $TF ./kitchensink -screenshot "$tmp/kitchensink.png" >/dev/null)
  # frost exercises the offscreen-layer path (a second render pass per frame).
  (cd examples && go run $TF ./frost -screenshot "$tmp/frost.png" >/dev/null)
  # controls is the controls kit on one page, through the Go API, with a popup open.
  (cd examples && go run $TF ./controls -theme dark -open menu -screenshot "$tmp/controls.png" >/dev/null)
  # The parity reference fixtures (roadmap UI-05): the GML settings form
  # and the Go settings/outliner fixture, each played through its
  # interaction script natively, one PNG per step. Their semantic checks run CPU-only
  # in the go test above; on a failure they leave the actual result and the
  # diff under $GFX_ARTIFACTS/parity/<fixture>/, naming the checkpoint.
  parity="$tmp/parity"
  if [ -n "${GFX_ARTIFACTS:-}" ]; then parity="$GFX_ARTIFACTS/parity/screenshots"; fi
  mkdir -p "$parity"
  (cd examples && go run $TF ./qml -file ../script/gml/testdata/parity/settings_form/Main.qml -w 900 -h 700 \
    -script @../script/gml/testdata/parity/settings_form/steps.txt -screenshot "$parity/settings_form.png" >/dev/null)
  # The Go settings/outliner fixture through the same native path (its
  # semantic checks stay CPU-only, in the go test above).
  (GFX_PARITY_SHOTS="$parity" go test $TF -count=1 -run '^TestParityGoSettingsNative$' ./ui/shell >/dev/null)
  # Each artifact checked on its own: under errexit only a list's last
  # command fails the script.
  for f in "$parity/settings_form.png" "$parity/settings_form-07-click-190-226.png" \
    "$parity/go_settings.png" "$parity/go_settings-18-checkpoint-outliner-row.png" \
    "$tmp/settings.png" "$tmp/kitchensink.png" "$tmp/frost.png" "$tmp/controls.png"; do
    if [ ! -s "$f" ]; then echo "smoke: $f is missing or empty"; exit 1; fi
  done
  rm -rf "$tmp"
  echo "screenshots ok"
else
  echo "wgpu-native missing; skipped (run scripts/fetch-wgpu.sh)"
fi
echo "== all checks passed"
