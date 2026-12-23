#!/usr/bin/env bash
# The full verification sweep: format, build+vet for every platform,
# all tests, and headless screenshot smoke. CI runs this; so should you.
set -euo pipefail
# GFX_TEST_FLAGS adds flags to every go test and go run below, e.g.
# GFX_TEST_FLAGS=-ldflags=-s on a Windows machine whose application-control
# policy blocks some freshly linked test binaries (a stripped build is a
# different binary and gets through).
TF="${GFX_TEST_FLAGS:-}"
# GFX_TEST_TIMEOUT is go test's -timeout, which is one package's, for the
# framework module. The default is for a real GPU, and render decides it:
# the slowest package by far, 591 s on an idle laptop with an integrated
# GPU (2026-12-23, 504 tests), and here it runs beside the other packages,
# so the default is half as much again. On software Vulkan render takes
# about 35 minutes, so the workflow sets its own.
TIMEOUT="${GFX_TEST_TIMEOUT:-900s}"
# GFX_TEST_TIMEOUT_EXAMPLES is the same for the examples module, whose
# slowest package takes 99 s on software Vulkan. Unset, it is
# GFX_TEST_TIMEOUT when that is set, else 300s. Two values because two
# packages can hang in one run, one in each module, and CI has to be done
# with both inside its job's own timeout.
TIMEOUT_EXAMPLES="${GFX_TEST_TIMEOUT_EXAMPLES:-${GFX_TEST_TIMEOUT:-300s}}"
# GFX_SMOKE_TIMEOUT bounds each program of the screenshot smoke (a number
# with s or m, as both timeout and go test read it). They take seconds.
SMOKE_TIMEOUT="${GFX_SMOKE_TIMEOUT:-300s}"
# The record of a failing run, for CI and for anyone who wants one:
# GFX_TEST_LOG is a file every stage's whole output is appended to as it
# comes, so a run that is killed leaves what it had printed, and
# GFX_TEST_SUMMARY (GitHub's $GITHUB_STEP_SUMMARY when unset) a Markdown
# file that gets what failed: for the tests each failing package and test
# with the lines it printed (internal/testreport), for any other stage its
# name and its last lines. Neither changes what is printed, and a run
# passes or fails as it would without them, except that a log or a summary
# that cannot be written fails it.
LOG="${GFX_TEST_LOG:-}"
SUMMARY="${GFX_TEST_SUMMARY:-${GITHUB_STEP_SUMMARY:-}}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# The framework is one module; examples/ is a second one (so the root
# module carries no demo-only dependencies) that replaces the root with ../.
MODULES=". examples"

stagelog=$(mktemp)
gostatus=$(mktemp)
trap 'rm -f "$stagelog" "$gostatus"' EXIT

# stage NAME FUNCTION [ARG...] runs one stage, stopping the sweep when it
# fails. The stage's output is printed as it comes, appended to the log as
# it comes, and kept, so that a failure can put its last lines in the
# summary. The function runs in a subshell with errexit on: its first
# failing command is the stage's status, and the pipe to tee does not hide
# it (PIPESTATUS).
stage() {
  local name=$1 st pipe
  shift
  echo "== $name"
  if [ -n "$LOG" ]; then echo "== $name" >> "$LOG"; fi
  : > "$stagelog"
  set +e
  ( set -e; "$@" ) 2>&1 | tee -a "$stagelog" ${LOG:+"$LOG"}
  pipe=("${PIPESTATUS[@]}")
  set -e
  st=${pipe[0]}
  if [ -n "$LOG" ] && [ "${pipe[1]}" -ne 0 ]; then
    echo "check: the output of $name could not be written to $LOG"
    exit 1
  fi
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
# failing package went unnoticed in the sweep for days.) go test's status
# also goes to the report, in a file written when go test returns: go test
# can fail with no package's FAIL line (a go.mod it cannot read, a kill
# between two packages), and the summary of that run must not be the
# packages that passed.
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
failedlabels=""
for m in $MODULES; do
  label=framework
  t=$TIMEOUT
  if [ "$m" != . ]; then label=$m; t=$TIMEOUT_EXAMPLES; fi
  set +e
  if [ -n "$report" ]; then
    rm -f "$gostatus"
    (cd "$m" || exit 1; go test $TF -count=1 -timeout "$t" ./... 2>&1; s=$?; echo "$s" > "$gostatus"; exit "$s") |
      "$report" -name "tests ($label)" -hide 'no test files' -gostatus "$gostatus" ${LOG:+-log "$LOG"} ${SUMMARY:+-summary "$SUMMARY"}
    st=("${PIPESTATUS[@]}")
  else
    (cd "$m" && go test $TF -count=1 -timeout "$t" ./... 2>&1) | { grep -v 'no test files' || true; }
    st=("${PIPESTATUS[0]}" 0)
  fi
  set -e
  if [ "${st[0]}" -ne 0 ] || [ "${st[1]}" -ne 0 ]; then
    failed="$failed $m"
    failedlabels="$failedlabels $label"
    # The report fails with go test when it is told go test's status. If
    # it passed all the same (the status never reached it), what it wrote
    # must not stand as the verdict on a run that failed.
    if [ -n "$report" ] && [ "${st[1]}" -eq 0 ]; then
      msg="tests ($label): go test exited with status ${st[0]}, and no package's result line says FAIL"
      echo "check: $msg"
      if [ -n "$LOG" ]; then echo "check: $msg" >> "$LOG"; fi
      if [ -n "$SUMMARY" ]; then
        printf '### check: %s\n\nThe run failed, whatever the summary of these tests above counts as passed: its last lines are there, and the whole output is in the log.\n\n' "$msg" >> "$SUMMARY"
      fi
    fi
  fi
done
if [ -n "$failed" ]; then
  echo "FAILED tests in:$failed"
  if [ -n "$LOG" ]; then echo "FAILED tests in:$failed" >> "$LOG"; fi
  if [ -n "$SUMMARY" ]; then printf '### check: the tests failed (%s), and the sweep stopped there\n\n' "${failedlabels# }" >> "$SUMMARY"; fi
  exit 1
fi

# shot runs one program of the smoke from examples/, under $bound. A
# program that hangs is named and fails the stage (timeout's status is 124,
# or 137 when the program had to be killed).
shot() {
  local st=0
  (cd examples && $bound "$@" >/dev/null) || st=$?
  if [ "$st" -eq 124 ] || [ "$st" -eq 137 ]; then echo "smoke: no end after $SMOKE_TIMEOUT: $*"; fi
  return "$st"
}

stage_smoke() {
  if [ -f "build/wgpu/libwgpu_native.so" ] || [ -f "build/wgpu/wgpu_native.dll" ] || [ -n "${GFX_WGPU_LIB:-}" ]; then
    # Every program gets a bound: a renderer that hangs would otherwise
    # hold the sweep until whoever started it gives up, which on CI is the
    # job's timeout, with nothing said about which program it was.
    # coreutils' timeout signals the process group it starts, so the
    # program ends with its go run and lets go of the stage's pipe (a
    # program that sleeps was ended so on Linux and in Git Bash,
    # 2026-12-23). Where there is no such timeout (the test below: Windows
    # has another program of that name) the programs run unbounded, as
    # they did.
    bound=""
    if timeout -k 1 5s true 2>/dev/null; then bound="timeout -k 10 $SMOKE_TIMEOUT"; fi
    tmp=$(mktemp -d)
    shot go run $TF ./settings -screenshot "$tmp/settings.png"
    shot go run $TF ./kitchensink -screenshot "$tmp/kitchensink.png"
    # frost exercises the offscreen-layer path (a second render pass per frame).
    shot go run $TF ./frost -screenshot "$tmp/frost.png"
    # controls is the controls kit on one page, through the Go API, with a popup open.
    shot go run $TF ./controls -theme dark -open menu -screenshot "$tmp/controls.png"
    # The parity reference fixtures (roadmap UI-05): the GML settings form
    # and the Go settings/outliner fixture, each played through its
    # interaction script natively, one PNG per step. Their semantic checks run CPU-only
    # in the go test above; on a failure they leave the actual result and the
    # diff under $GFX_ARTIFACTS/parity/<fixture>/, naming the checkpoint.
    parity="$tmp/parity"
    if [ -n "${GFX_ARTIFACTS:-}" ]; then parity="$GFX_ARTIFACTS/parity/screenshots"; fi
    mkdir -p "$parity"
    shot go run $TF ./qml -file ../script/gml/testdata/parity/settings_form/Main.qml -w 900 -h 700 \
      -script @../script/gml/testdata/parity/settings_form/steps.txt -screenshot "$parity/settings_form.png"
    # The Go settings/outliner fixture through the same native path (its
    # semantic checks stay CPU-only, in the go test above). go test's own
    # timeout is its bound.
    (GFX_PARITY_SHOTS="$parity" go test $TF -count=1 -timeout "$SMOKE_TIMEOUT" -run '^TestParityGoSettingsNative$' ./ui/shell >/dev/null)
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
