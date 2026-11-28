#!/usr/bin/env bash
# The optional Qt side of the UI parity corpus (roadmap UI-03): run every
# fixture of script/gml/testdata/parity in Qt 6.10.1 (Basic style,
# offscreen, software) and compare each step's summary with the recorded
# one; a difference is printed per step (and, with GFX_ARTIFACTS set,
# written there). Default `go test` never needs Qt: these tests skip
# without GFX_QT_TESTRUNNER.
#
#   scripts/parity-qt.sh            # QTBIN defaults to ~/Qt/6.10.1/gcc_64/bin
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
QTBIN="${QTBIN:-$HOME/Qt/6.10.1/gcc_64/bin}"
if [ ! -x "$QTBIN/qmltestrunner" ]; then
  echo "parity-qt: no qmltestrunner in $QTBIN (set QTBIN)"; exit 2
fi
cd "$ROOT"
GFX_QT_TESTRUNNER="$QTBIN/qmltestrunner" go test -count=1 -run 'TestParityQt' -v ./script/gml | grep -E '^(---|    ---|ok|FAIL|        )'
