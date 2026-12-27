#!/usr/bin/env bash
# The checks, one bucket a run (docs/headless-and-ci.md, "Test buckets"):
#
#   scripts/check.sh smoke       gofmt, build+vet for every platform, the
#                                layering test, gml diagnostics and the
#                                headless screenshot smoke: no test suite
#   scripts/check.sh regression  the tests of both modules with -short:
#                                every test that is not marked long
#   scripts/check.sh [full]      everything: the smoke bucket's stages, with
#                                every test (the long ones too) before the
#                                screenshots. CI runs this, as several
#                                jobs (GFX_TEST_SHARD, below)
#
# smoke and regression are for a developer's machine with a GPU, when a
# reviewer has passed a ticket, and are to take five minutes each at most;
# without the wgpu-native library they do not start (GFX_ALLOW_NO_GPU, far
# below). full is for CI, an hour at most. A ticket's own tests (the point
# bucket) are run by name with go test -run and are not this script's.
set -euo pipefail
USAGE="usage: scripts/check.sh [smoke|regression|full]"
if [ $# -gt 1 ]; then
  echo "check: one bucket a run, not $#" >&2
  echo "$USAGE" >&2
  exit 2
fi
BUCKET="${1-full}"
case "$BUCKET" in
  smoke | regression | full) ;;
  *)
    echo "check: no bucket named '$BUCKET'" >&2
    echo "$USAGE" >&2
    exit 2
    ;;
esac
# GFX_TEST_SHARD splits the tests of the full or the regression bucket
# over several runs, for CI, where render alone takes 40 minutes and more
# on software Vulkan and its package's timeout was near (board ticket
# #342). Unset, which is how a developer's machine runs this script,
# nothing is split: render is tested once, whole, with every other
# package. Set, it is one of
#
#   GFX_TEST_SHARD=i/n     shard i of n (1 to n) of render's tests, and
#                          nothing else: no gofmt, build, vet, no other
#                          package, no screenshot
#   GFX_TEST_SHARD=rest/n  the bucket as it is but for render's tests,
#                          which it leaves to the n shards and says so
#
# so that rest/n and 1/n to n/n, run side by side, are the bucket: every
# test once. Which shard a test of render is in is a function of its name
# and n alone (internal/testshard: a hash of the name, modulo n), so two
# runs agree without talking to each other and a new test moves no other.
# A shard lists render's tests (go test -list), runs its own by a -run
# pattern of their names, under -v, and then checks that the tests that
# ran are the ones it was given, each once. Every run under the variable
# checks that the n shards hold every listed test exactly once. Benchmarks
# are in no shard: go test does not run them without -bench. Subtests stay
# with their test. Anything else in the variable is an error, before
# anything runs, as is the variable with smoke, which runs no test.
#
# One run sees its own part alone, so the runs being one split is not
# something any of them can check from its variable: with the 6/6 run
# missing, or one run counting in fives, every run is green and tests ran
# nowhere. GFX_TEST_SHARD_MATRIX names the file that says which runs there
# are, the workflow, and each run then checks that its matrix is one split
# in this run's n: rest/n and 1/n to n/n, each once (internal/testshard
# -matrix). The workflow sets it; by hand, where the runs are the ones
# someone types, it is left unset.
SHARD="${GFX_TEST_SHARD:-}"
MATRIX="${GFX_TEST_SHARD_MATRIX:-}"
if [ -n "$MATRIX" ] && [ -z "$SHARD" ]; then
  echo "check: GFX_TEST_SHARD_MATRIX is set and GFX_TEST_SHARD is not: the matrix is checked by a run that is a part of it" >&2
  exit 2
fi
SHARD_I=""
SHARD_N=""
if [ -n "$SHARD" ]; then
  SHARD_I="${SHARD%%/*}"
  SHARD_N="${SHARD#*/}"
  shard_ok=1
  # Digits alone, no leading 0 (the shell would read it as octal), four at
  # most; i is 1 to n, n is 1 to 64, as internal/testshard has it.
  case "$SHARD" in */*) ;; *) shard_ok="" ;; esac
  case "$SHARD_N" in '' | 0* | *[!0-9]* | ?????*) shard_ok="" ;; esac
  if [ "$SHARD_I" != rest ]; then
    case "$SHARD_I" in '' | 0* | *[!0-9]* | ?????*) shard_ok="" ;; esac
  fi
  if [ -n "$shard_ok" ] && [ "$SHARD_N" -gt 64 ]; then shard_ok=""; fi
  if [ -n "$shard_ok" ] && [ "$SHARD_I" != rest ] && [ "$SHARD_I" -gt "$SHARD_N" ]; then shard_ok=""; fi
  if [ -z "$shard_ok" ]; then
    echo "check: GFX_TEST_SHARD='$SHARD' is neither i/n (shard i of n of render's tests, i from 1 to n, n to 64) nor rest/n (the bucket without render's tests)" >&2
    exit 2
  fi
  if [ "$BUCKET" = smoke ]; then
    echo "check: GFX_TEST_SHARD splits the tests, and smoke runs none" >&2
    exit 2
  fi
fi
# -short is what leaves the long tests out: each of them starts with its
# package's long(t), which skips under it.
#
# The regression bucket tests four packages at a time, where go test's own
# number is one a core. On a developer's machine that is sixteen test
# binaries linking and running at once, and what depends on the clock or
# opens a GPU device then fails for no fault of its own: on the laptop
# (16 logical cores, 2026-12-23) audio's TestReviewCI334LateJudgedByLongWrites
# and gpu's TestWriteTextureBandsChunks failed so in the first run. Four
# costs no time, since render alone takes most of the run, and is what
# CI's four cores give the full bucket. GFX_TEST_FLAGS=-p=N changes it.
# (Both tests have since been changed: the audio test is judged beside a
# control device, as TestStats is, and gpu's helpers say why a device did
# not open. Four stays: nothing was gained by sixteen.)
#
# The full bucket says -short=false, which is go test's own default: so
# that a -short from the environment (GOFLAGS=-short, GFX_TEST_FLAGS=-short)
# cannot turn the full bucket into the short one without a word. The
# command line is read after GOFLAGS, and the flag comes after
# GFX_TEST_FLAGS on it.
SHORT=""
SHORTFLAG="-short=false"
JOBS=""
if [ "$BUCKET" = regression ]; then
  SHORT="-short"
  SHORTFLAG="-short"
  JOBS="-p 4"
fi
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
# about 44 minutes (2,626 s, 2026-12-25), so the workflow splits it
# (GFX_TEST_SHARD) and sets its own.
TIMEOUT="${GFX_TEST_TIMEOUT:-900s}"
# GFX_TEST_TIMEOUT_EXAMPLES is the same for the examples module, whose
# slowest packages took 300 s on software Vulkan on 2026-12-25 (99 s two
# days before), so the workflow sets its own here too. Unset, it is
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
# name and its last lines. A run passes or fails as it would without them,
# except that a log or a summary that cannot be written fails it.
#
# With either set the tests run under go test -v, which is the one way go
# test prints each test's time: the summary of the tests, of a run that
# passes too, then ends with the slowest tests (package, test, seconds),
# which is where to look when a package nears its timeout, and the log has
# every test's lines. The report keeps -v's lines off the terminal (-quiet):
# a package that passes prints its "ok" line as it does without -v, and one
# that fails prints everything, its passing tests too. After each module's
# packages the report prints the same tests' times as plain text (-times),
# between the lines "== test times (tests (framework))" and "== end of
# test times": the summary is a file here and a web page on GitHub, and
# what is printed is in the job's log, which a terminal reads (gh run view
# --log; docs/headless-and-ci.md has the command). Under -v
# testing.Verbose() is true, and nothing in the tree does more for it than
# log a line (render's debug pictures are GFX_TEST_PICS's). With neither
# set nothing is different: no -v, and the output is go test's own.
LOG="${GFX_TEST_LOG:-}"
SUMMARY="${GFX_TEST_SUMMARY:-${GITHUB_STEP_SUMMARY:-}}"
VERBOSE=""
if [ -n "$LOG" ] || [ -n "$SUMMARY" ]; then VERBOSE="-v"; fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# The framework is one module; examples/ is a second one (so the root
# module carries no demo-only dependencies) that replaces the root with ../.
MODULES=". examples"

stagelog=$(mktemp)
gostatus=$(mktemp)
# What a run under GFX_TEST_SHARD works from: render's tests as go test
# lists them, the shard's -run pattern, the verdicts its run printed, and
# for rest/n the packages that are not render.
sharddir=$(mktemp -d)
shardlist="$sharddir/list"
shardpattern="$sharddir/pattern"
shardran="$sharddir/ran"
restpkgs="$sharddir/packages"
trap 'rm -rf "$stagelog" "$gostatus" "$sharddir"' EXIT
shardtool="$ROOT/build/testshard"
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) shardtool="$shardtool.exe" ;; esac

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

# stage_shards is the first stage of every run under GFX_TEST_SHARD: it
# lists render's tests and checks that the n shards hold each of them
# exactly once, by name and by what their -run patterns choose, and, when
# GFX_TEST_SHARD_MATRIX names the workflow, that the workflow's matrix is
# that split whole. For a shard it then writes the shard's pattern; for
# rest/n the packages to test, which are all of the framework's but
# render. A list with a line that is not a name (something printed before
# the names), a list with no test in it, a shard with none and a render
# that go list does not name each fail the stage: nothing is run on a
# guess.
stage_shards() {
  local mod
  mkdir -p build
  go build $TF -o "$shardtool" ./internal/testshard
  # Standard output alone is the list; what the build prints is not.
  go test $TF -list '.*' ./render > "$shardlist"
  "$shardtool" -check "$SHARD_N" ${MATRIX:+-matrix "$MATRIX"} < "$shardlist"
  if [ "$SHARD_I" = rest ]; then
    mod=$(go list -m)
    go list ./... > "$sharddir/all"
    if ! grep -Fxq "$mod/render" "$sharddir/all"; then
      echo "check: $mod/render is not among the packages go list ./... names, so it cannot be left out"
      exit 1
    fi
    grep -Fxv "$mod/render" "$sharddir/all" > "$restpkgs"
    echo "check: render's tests are left to the shards (GFX_TEST_SHARD=1/$SHARD_N to $SHARD_N/$SHARD_N): this run tests the other $(wc -l < "$restpkgs" | tr -d ' ') packages of the framework, and the examples"
  else
    "$shardtool" -shard "$SHARD" < "$shardlist" > "$shardpattern"
    echo "check: shard $SHARD_I of $SHARD_N is $("$shardtool" -shard "$SHARD" -names < "$shardlist" | wc -l | tr -d ' ') of them, chosen by a -run pattern of $(wc -c < "$shardpattern" | tr -d ' ') bytes"
  fi
}

# stage_ran is a shard's last stage: the tests whose verdicts the report
# read are the shard's, each once and no other.
stage_ran() {
  "$shardtool" -shard "$SHARD" -ran "$shardran" < "$shardlist"
}

# run_tests runs the tests of both modules, without the long ones ($SHORT)
# in the regression bucket. It is not a stage: it tests both modules
# whatever the first one's result, and then ends the run itself when
# either failed. Under GFX_TEST_SHARD=rest/n the framework's packages are
# the ones stage_shards wrote, and under i/n the one run is render's with
# the shard's pattern, under -v whatever else is set: the report then has
# every test's verdict to write for stage_ran.
run_tests() {
  local mods="$MODULES" what v more
  if [ -n "$SHARD_I" ] && [ "$SHARD_I" != rest ]; then mods="."; fi
  echo "== tests${SHORT:+ ($SHORT)}"
  # go test's output goes through internal/testreport, which passes it on
  # (without the "no test files" lines, and without what -v adds for a
  # package that passes) and writes the log and the summary.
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
    # A shard is held to its tests by what the report reads, so there is
    # none without it.
    if [ -n "$SHARD_I" ] && [ "$SHARD_I" != rest ]; then
      echo "check: $report does not run here, and a shard is checked against the verdicts it reads: GFX_TEST_SHARD=$SHARD cannot run"
      exit 1
    fi
    echo "check: $report does not run here; test output is passed on without a log or a summary"
    report=""
  fi
  tests="tests${SHORT:+ $SHORT}"
  failed=""
  failedlabels=""
  for m in $mods; do
    label=framework
    t=$TIMEOUT
    if [ "$m" != . ]; then label=$m; t=$TIMEOUT_EXAMPLES; fi
    # What go test is given, after its flags; the report's -v, and the
    # report's flags after the usual ones.
    what=(./...)
    v=$VERBOSE
    more=()
    if [ "$m" = . ] && [ "$SHARD_I" = rest ]; then
      label="framework, without render"
      # Import paths, a line each: no space in any, so the words are they.
      what=($(cat "$restpkgs"))
    elif [ "$m" = . ] && [ -n "$SHARD_I" ]; then
      label="render, shard $SHARD_I of $SHARD_N"
      what=(-run "$(cat "$shardpattern")" ./render)
      v=-v
      more=(-tests "$shardran")
    fi
    set +e
    if [ -n "$report" ]; then
      rm -f "$gostatus"
      (cd "$m" || exit 1; go test $JOBS $TF $v $SHORTFLAG -count=1 -timeout "$t" "${what[@]}" 2>&1; s=$?; echo "$s" > "$gostatus"; exit "$s") |
        "$report" -name "$tests ($label)" -hide 'no test files' -gostatus "$gostatus" ${v:+-quiet} ${v:+-times} ${LOG:+-log "$LOG"} ${SUMMARY:+-summary "$SUMMARY"} ${more[@]+"${more[@]}"}
      st=("${PIPESTATUS[@]}")
    else
      (cd "$m" && go test $JOBS $TF $SHORTFLAG -count=1 -timeout "$t" "${what[@]}" 2>&1) | { grep -v 'no test files' || true; }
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
        msg="$tests ($label): go test exited with status ${st[0]}, and no package's result line says FAIL"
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
}

# shot runs one program of the smoke from examples/, under $bound. A
# program that hangs is named and fails the stage (timeout's status is 124,
# or 137 when the program had to be killed).
shot() {
  local st=0
  (cd examples && $bound "$@" >/dev/null) || st=$?
  if [ "$st" -eq 124 ] || [ "$st" -eq 137 ]; then echo "smoke: no end after $SMOKE_TIMEOUT: $*"; fi
  return "$st"
}

# have_wgpu: whether there is a wgpu-native library to render with, where
# the tests and the examples look for it. Only this platform's file
# counts (gpu/wgpu_native.go): a tree that holds another platform's
# library alone, as one shared between Windows and WSL can, has none to
# load, and every GPU test would skip under a bucket that said it passed.
case "$(uname -s)" in
  MINGW* | MSYS* | CYGWIN*) WGPU_FILE=wgpu_native.dll ;;
  Darwin*) WGPU_FILE=libwgpu_native.dylib ;;
  *) WGPU_FILE=libwgpu_native.so ;;
esac
have_wgpu() {
  [ -f "build/wgpu/$WGPU_FILE" ] || [ -n "${GFX_WGPU_LIB:-}" ]
}
nogpu=""
NOGPU="check: wgpu-native missing and GFX_ALLOW_NO_GPU set: the GPU tests and the screenshots are skipped, so this is not the $BUCKET bucket (run scripts/fetch-wgpu.sh, or set GFX_WGPU_LIB)"

# refuse MESSAGE ends a smoke or regression run that has no GPU library
# to run on, before any stage, with a status of its own (3): what failed
# is the machine's set-up, not the tree.
refuse() {
  echo "check: $1"
  if [ -n "$LOG" ]; then echo "check: $1" >> "$LOG"; fi
  if [ -n "$SUMMARY" ]; then printf '### check: %s did not run\n\n%s\n\n' "$BUCKET" "$1" >> "$SUMMARY"; fi
  exit 3
}

stage_smoke() {
  if have_wgpu; then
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
    # workbench is a window of docked panes (ui/workbench), with a folder open.
    shot go run $TF ./workbench -screenshot "$tmp/workbench.png" ../ui/dock
    # editor is a text editor on ui/codeview, with its own sample in it.
    shot go run $TF ./editor -screenshot "$tmp/editor.png"
    # The parity reference fixtures (roadmap UI-05): the GML settings form
    # and the Go settings/outliner fixture, each played through its
    # interaction script natively, one PNG per step. Their semantic checks run CPU-only
    # in the tests (run_tests); on a failure they leave the actual result and the
    # diff under $GFX_ARTIFACTS/parity/<fixture>/, naming the checkpoint.
    parity="$tmp/parity"
    if [ -n "${GFX_ARTIFACTS:-}" ]; then parity="$GFX_ARTIFACTS/parity/screenshots"; fi
    mkdir -p "$parity"
    shot go run $TF ./qml -file ../script/gml/testdata/parity/settings_form/Main.qml -w 900 -h 700 \
      -script @../script/gml/testdata/parity/settings_form/steps.txt -screenshot "$parity/settings_form.png"
    # The Go settings/outliner fixture through the same native path (its
    # semantic checks stay CPU-only, in the tests). go test's own timeout
    # is its bound.
    (GFX_PARITY_SHOTS="$parity" go test $TF -count=1 -timeout "$SMOKE_TIMEOUT" -run '^TestParityGoSettingsNative$' ./ui/shell >/dev/null)
    # Each artifact checked on its own: under errexit only a list's last
    # command fails the script.
    for f in "$parity/settings_form.png" "$parity/settings_form-07-click-190-226.png" \
      "$parity/go_settings.png" "$parity/go_settings-18-checkpoint-outliner-row.png" \
      "$tmp/settings.png" "$tmp/kitchensink.png" "$tmp/frost.png" "$tmp/controls.png" "$tmp/workbench.png" "$tmp/editor.png"; do
      if [ ! -s "$f" ]; then echo "smoke: $f is missing or empty"; exit 1; fi
    done
    rm -rf "$tmp"
    echo "screenshots ok"
  else
    echo "wgpu-native missing; skipped (run scripts/fetch-wgpu.sh)"
  fi
}

# smoke and regression are for a machine with a GPU, and each is read by
# its status: with no wgpu-native library the screenshots are skipped and
# every GPU test skips, and a run that passed so would be taken for one
# that rendered. So each refuses to start without the library, unless
# GFX_ALLOW_NO_GPU is set (to anything), which is for a machine that has
# none and still wants the rest; the run then says what it left out. A
# GFX_WGPU_LIB that names no file is refused whatever else is set: the
# tests look nowhere else once it is set, and skip or fail one by one.
# full is as it was: CI's Windows job and a machine without the library
# run it and cover less.
if [ "$BUCKET" != full ]; then
  if [ -n "${GFX_WGPU_LIB:-}" ] && [ ! -f "$GFX_WGPU_LIB" ]; then
    refuse "GFX_WGPU_LIB names a file that is not there: $GFX_WGPU_LIB"
  fi
  if ! have_wgpu; then nogpu=1; fi
  if [ -n "$nogpu" ] && [ -z "${GFX_ALLOW_NO_GPU:-}" ]; then
    refuse "no wgpu-native library (build/wgpu, or GFX_WGPU_LIB): $BUCKET is for a machine with a GPU. Run scripts/fetch-wgpu.sh, or point GFX_WGPU_LIB at the library of another checkout; GFX_ALLOW_NO_GPU=1 runs the bucket without it, GPU tests and screenshots skipped"
  fi
  # Allowed to run without the library, the run says what it is, first
  # and last.
  if [ -n "$nogpu" ]; then
    echo "$NOGPU"
    if [ -n "$LOG" ]; then echo "$NOGPU" >> "$LOG"; fi
  fi
fi
# smoke writes to the summary only when a stage fails, so one that cannot
# be written is found now and not on the day it is needed (the other
# buckets write to it whatever the result, and fail on it then).
if [ "$BUCKET" = smoke ] && [ -n "$SUMMARY" ] && ! : 2>/dev/null >> "$SUMMARY"; then
  echo "check: the summary cannot be written to $SUMMARY"
  exit 1
fi

# A run under GFX_TEST_SHARD says what part of the bucket it is, first.
SHARDNOTE=""
if [ "$SHARD_I" = rest ]; then
  SHARDNOTE="check: GFX_TEST_SHARD=$SHARD: this run is the $BUCKET bucket without render's tests, which are left to the shards (GFX_TEST_SHARD=1/$SHARD_N to $SHARD_N/$SHARD_N)"
elif [ -n "$SHARD_I" ]; then
  SHARDNOTE="check: GFX_TEST_SHARD=$SHARD: this run is shard $SHARD_I of $SHARD_N of render's tests${SHORT:+ ($SHORT)} and nothing else of the $BUCKET bucket (GFX_TEST_SHARD=rest/$SHARD_N is the rest of it)"
fi
if [ -n "$SHARDNOTE" ]; then
  echo "$SHARDNOTE"
  if [ -n "$LOG" ]; then echo "$SHARDNOTE" >> "$LOG"; fi
fi

# The buckets. full is the sweep as it always was, in its order: the tests
# come before the screenshots, and the first stage that fails ends the run.
# A shard of render's tests is three stages of its own and none of these.
if [ -n "$SHARD_I" ] && [ "$SHARD_I" != rest ]; then
  stage "render's tests, shared out over $SHARD_N" stage_shards
  run_tests
  stage "shard $SHARD_I of $SHARD_N ran what it was given" stage_ran
else
  if [ "$BUCKET" != regression ]; then
    stage "gofmt" stage_gofmt
    stage "build+vet GOOS=linux" stage_build linux amd64
    stage "build+vet GOOS=windows" stage_build windows amd64
    stage "build+vet GOOS=js" stage_build js wasm
    stage "layering" stage_layering
    stage "gml diagnostics" stage_gml
  fi
  if [ "$BUCKET" != smoke ]; then
    if [ "$SHARD_I" = rest ]; then
      stage "render's tests, shared out over $SHARD_N" stage_shards
    fi
    run_tests
  fi
  if [ "$BUCKET" != regression ]; then
    stage "headless screenshot smoke" stage_smoke
  fi
fi
# What part of the bucket this was, again, where the last lines are read.
if [ -n "$SHARDNOTE" ]; then echo "$SHARDNOTE"; fi
# Said again where the run's last lines are read.
if [ -n "$nogpu" ]; then echo "$NOGPU"; fi
# How long the bucket took, and a word when smoke or regression is past its
# five minutes on this machine: said, not failed, because a busy machine or
# a cold build cache is slower through no fault of the tree.
took=$SECONDS
note=""
if [ "$BUCKET" != full ] && [ "$took" -gt 300 ]; then note=", over the bucket's 5 minutes"; fi
echo "== $BUCKET${SHARD:+ (GFX_TEST_SHARD=$SHARD)}: $((took / 60)) min $((took % 60)) s$note"
echo "== all checks passed"
