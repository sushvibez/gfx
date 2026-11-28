# UI parity reference corpus

This is the reference corpus from roadmap UI-01
([docs/roadmap-gpui-qml.md](../../../../docs/roadmap-gpui-qml.md)). It
holds five small original fixtures that both Qt and the `.gml` engine
load, each with a script of inputs. `corpus.json` records each case's
initial state, inputs, expected outputs, Qt version, fixture font, scope
and paired examples, plus the result each engine gave when last recorded.

| Case | Covers | Paired Go example | Paired corpus page |
| --- | --- | --- | --- |
| `settings_form` | text field, switch, slider, combo box, Tab order, a bound summary | `examples/settings` | `settings` |
| `overlay_menu` | menu, modal popup, Escape, outside-click consumption | `examples/controls`, `examples/overlays` | `popups` |
| `virtual_list` | a 10,000-row ListView, click, keyboard and wheel | `examples/kitchensink` | `lists` |
| `editable_text` | caret, selection replacement, password, validator, TextArea | `examples/kitchensink` | `textinputs` |
| `animated_panel` | a Behavior-animated position bound to a property | `examples/states` | `states` |

The fixtures are original, not taken from the GPL QML-Examples-Collection,
so they live in the repository and run without it. Each one names its
observable state in one `objectName: "summary"` Text. The corpus pages
stay the broader visual reference through `scripts/qml-compare.sh` and
`scripts/qml-trio.sh`.

## Running both engines

Qt 6.10.1 lives at `~/Qt/6.10.1/gcc_64`, and the native side needs
wgpu-native in `build/wgpu`. `qml-interact.sh` reads pages from
`$CORPUS/examples/<name>/Main.qml`, so point it at a directory of links:

```sh
mkdir -p /tmp/parity-corpus/examples
for p in settings_form overlay_menu virtual_list editable_text animated_panel; do
  ln -sfn "$PWD/script/gml/testdata/parity/$p" /tmp/parity-corpus/examples/$p
done
bash scripts/qml-compare.sh settings   # once, for the imports and shim it builds
for p in settings_form overlay_menu virtual_list editable_text animated_panel; do
  QT_QUICK_CONTROLS_STYLE=Basic CORPUS=/tmp/parity-corpus OUT=/tmp/parity-interact \
    bash scripts/qml-interact.sh $p script/gml/testdata/parity/$p/steps.txt
done
```

The script writes one image per step for each engine. Each pair is
`/tmp/parity-interact/pairs/<case>/NN.png`, with Qt on the left and ours
on the right.

## Semantic replay (UI-02)

`shell.SemanticReplay` plays a fixture's `steps.txt` with no GPU, on
virtual time. Each step settles for 700 ms, the time the Qt case waits.
At each checkpoint it records the focused control, the selected items,
and every element that has an `objectName`: its text, value, bounds and
visibility. A script with `checkpoint NAME` steps records there, and one
without records after every step. `wait MS` adds MS of animation time.
Each fixture that builds has its result in `<case>/semantic.json`.
`TestParitySemanticReplay` replays it twice and compares both runs with
that file. Re-record it with
`go test ./script/gml -run TestParitySemanticReplay -args -update-semantic`
when a change is intended, and update `current.gml` in `corpus.json`
with it.

## Checking the Qt side

`corpus.json` holds the exact text of each fixture's summary in Qt
(`initialSummary`, and `summary` on each checkpoint). The optional Qt
runner, `scripts/parity-qt.sh`, plays every fixture in Qt through the
same generated host and reads its summary back after each step. Any
difference is reported per step, with the checkpoint's expectation and
both texts:

```text
animated_panel, after step 1 (open=true; once settled the panel is at x=0 and the button reads Close panel): Qt shows "open=true x=0", recorded "open=true x=99"
```

The script wraps `TestParityQtCheckpoints` and `TestParityQtRunnerReportsDiff`,
which `go test` skips unless `GFX_QT_TESTRUNNER` is set.
`TestParityGMLMatchesQt` compares our semantic replay's summaries with
them. The checkpoints where they differ must equal `current.gmlDiffers`.

## Support matrix (UI-06)

`matrix.tsv` lists every import, type and behaviour the corpus uses. Its
columns are area, name, status, evidence and note. The status is
`supported`, `partial`, `unsupported` or `experimental`. Evidence is one
or both of the following:

- `test:<Go test>`, a test defined somewhere in the repository
- `replay:<case>@<step>`, a corpus checkpoint where our summary equals
  Qt's (`@0` is the initial state)

`TestParitySupportMatrix` rejects a supported or partial row without
evidence, and any row that is not supported must have a note. It also
rejects a test that does not exist, and a replay checkpoint whose fixture
does not build or differs from Qt (`current.gmlDiffers`). A regression
therefore cannot leave a stale claim behind. Widen a claim only by adding
its evidence first.

## Adding an acceptance case

1. Write `<case>/Main.qml`. Use original QML only, with plain
   `import QtQuick` and `import QtQuick.Controls`, a fixed 480×360 layout,
   and one `Text { objectName: "summary" }` whose text states everything
   the case checks.
2. Write `<case>/steps.txt` in the interaction script language
   (`ui/shell/script.go`). Add `checkpoint NAME` steps if you want
   named checkpoints.
3. Run Qt on it. Use the run command above with `QT_QUICK_CONTROLS_STYLE=Basic`,
   then copy each step's summary text into a new `corpus.json` case: the
   initial state, `initialSummary`, and a checkpoint per step that
   matters, with `expect` in words and `summary` exactly. Fill in the
   scope, the pairs, and `current`.
4. Run `GFX_QT_TESTRUNNER=… go test ./script/gml -run TestParityQtCheckpoints`
   to confirm Qt agrees.
5. Run `go test ./script/gml -run TestParitySemanticReplay -args -update-semantic`
   to record our result. Then set `current.gmlBuildError` and
   `current.gmlDiffers` until `go test ./script/gml -run TestParity`
   passes.
6. Add or update the `matrix.tsv` rows for what the case covers, citing
   its checkpoints.

## Recording

`go test ./script/gml -run TestParityCorpus` checks the following:

- every case is complete
- every step file parses with the shell's script parser
- checkpoints point at real steps
- paired examples exist
- the recorded gml build result is still true

When engine work changes a fixture's result, re-run both engines, update
`current` (and `gmlBuildError`) and `recorded`, and commit them with the
change. UI-03 pins the fixture font and adds the Qt side to the
optional runner.
