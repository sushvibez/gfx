#!/usr/bin/env bash
# The full verification sweep: format, build+vet for every platform,
# all tests, and headless screenshot smoke. CI runs this; so should you.
set -euo pipefail
# GFX_TEST_FLAGS adds flags to every go test and go run below, e.g.
# GFX_TEST_FLAGS=-ldflags=-s on a Windows machine whose application-control
# policy blocks some freshly linked test binaries (a stripped build is a
# different binary and gets through).
TF="${GFX_TEST_FLAGS:-}"
# GFX_TEST_TIMEOUT is go test's -timeout, a package: 300s fits every
# package on a real GPU with room to spare. The render suite on software
# Vulkan takes longer than that, so the workflow sets its own.
TIMEOUT="${GFX_TEST_TIMEOUT:-300s}"
# The record of a failing run, for CI and for anyone who wants one:
# GFX_TEST_LOG is a file every stage's whole output is appended to, and
# GFX_TEST_SUMMARY (GitHub's $GITHUB_STEP_SUMMARY when unset) a Markdown
# file that gets what failed: for the tests each failing package and test
# with the lines it printed (internal/testreport), for any other stage its
# name and its last lines. Neither changes what is printed or the exit
# status.
LOG="${GFX_TEST_LOG:-}"
SUMMARY="${GFX_TEST_SUMMARY:-${GITHUB_STEP_SUMMARY:-}}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# The framework is one module; examples/ is a second one (so the root
# module carries no demo-only dependencies) that replaces the root with ../.
MODULES=". examples"

stagelog=$(mktemp)
trap 'rm -f "$stagelog"' EXIT

# stage NAME FUNCTION [ARG...] runs one stage, stopping the sweep when it
# fails. The stage's output is printed as it comes and kept, so that a
# failure can put its last lines in the summary. The function runs in a
# subshell with errexit on: its first failing command is the stage's
# status, and the pipe to tee does not hide it (PIPESTATUS).
stage() {
  local name=$1 st
  shift
  echo "== $name"
  set +e
  ( set -e; "$@" ) 2>&1 | tee "$stagelog"
  st=${PIPESTATUS[0]}
  set -e
  if [ -n "$LOG" ]; then { echo "== $name"; cat "$stagelog"; } >> "$LOG"; fi
  if [ "$st" -ne 0 ]; then
    if [ -n "$SUMMARY" ]; then
      { printf '### check: %s failed\n\n```\n' "$name"; tail -n 40 "$stagelog"; printf '```\n\n'; } >> "$SUMMARY"
    fi
    exit "$st"
  fi
}

stage_gofmt() {
  local unformatted
  unformatted=$(gofmt -l . | grep -v '^build/' || true)
  if [ -n "$unformatted" ]; then echo "needs gofmt:"; echo "$unformatted"; exit 1; fi
}

stage_build() {
  local m
  for m in $MODULES; do
    (cd "$m" && GOOS=$1 GOARCH=$2 go build ./... && GOOS=$1 GOARCH=$2 go vet ./...)
  done
}

stage_layering() {
  go test $TF -count=1 ./internal/layering/...
}

# Strict validation (roadmap UI-28) over the parity corpus and the clean
# fixture: any finding fails the sweep with its file, line and column.
stage_gml() {
  go run $TF ./script/cmd/gmlcheck script/gml/testdata/parity script/cmd/gmlcheck/testdata/valid
}

stage "gofmt" stage_gofmt
stage "build+vet GOOS=linux" stage_build linux amd64
stage "build+vet GOOS=windows" stage_build windows amd64
stage "build+vet GOOS=js" stage_build js wasm
stage "layering" stage_layering
stage "gml diagnostics" stage_gml

echo "== tests"
# go test's output goes through internal/testreport, which passes it on
# (without the "no test files" lines) and writes the log and the summary.
# Two statuses decide the stage, and neither is the filter's alone: go
# test's own, and the report's, which is 1 when it read a failing package.
# (Piping go test straight into grep once threw its status away, and a
# failing package went unnoticed in the sweep for days.)
mkdir -p build
report="$ROOT/build/testreport"
if [ "$(go env GOHOSTOS)" = windows ]; then report="$report.exe"; fi
go build $TF -o "$report" ./internal/testreport
# A machine whose application-control policy blocks the fresh binary still
# gets its tests run and judged: the output is then filtered as it used to
# be, with no log and no summary.
if ! "$report" </dev/null >/dev/null 2>&1; then
  echo "check: $report does not run here; test output is passed on without a log or a summary"
  report=""
fi
failed=""
for m in $MODULES; do
  label=framework
  if [ "$m" != . ]; then label=$m; fi
  set +e
  if [ -n "$report" ]; then
    (cd "$m" && go test $TF -count=1 -timeout "$TIMEOUT" ./... 2>&1) |
      "$report" -name "tests ($label)" -hide 'no test files' ${LOG:+-log "$LOG"} ${SUMMARY:+-summary "$SUMMARY"}
    st=("${PIPESTATUS[@]}")
  else
    (cd "$m" && go test $TF -count=1 -timeout "$TIMEOUT" ./... 2>&1) | { grep -v 'no test files' || true; }
    st=("${PIPESTATUS[0]}" 0)
  fi
  set -e
  if [ "${st[0]}" -ne 0 ] || [ "${st[1]}" -ne 0 ]; then failed="$failed $m"; fi
done
if [ -n "$failed" ]; then echo "FAILED tests in:$failed"; exit 1; fi

stage_smoke() {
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
}

stage "headless screenshot smoke" stage_smoke
echo "== all checks passed"
