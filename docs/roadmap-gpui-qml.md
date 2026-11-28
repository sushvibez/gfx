# GPUI and Qt Quick/QML parity roadmap

GPUI is the reference for Go-authored UI architecture, interaction-heavy desktop tools and throughput. Qt Quick is the reference for the documented GML subset, control behavior, international text, accessibility and diagnostics. This roadmap covers application UI, the game HUD and the editor UI. The separate engine roadmap covers sprites, tilemaps, physics and other 2D gameplay systems. [Engine roadmap](roadmap-godot-unreal.md)

## How to implement

- Pick the highest-priority unblocked ticket. P0 establishes repeatable evidence, P1 makes the controls and authoring workflows usable, P2 closes production gaps, and P3 expands coverage based on measured needs. Dependencies are explicit in the tables. Independent tickets can land in either order.
- Land one behavioral change and its acceptance check together. Start the test at the entry point a caller already uses. Add failing cases for new behavior before changing production code. Preserve existing Go APIs and GML documents where reasonably possible.
- Keep GPU-free tests in the owning package, use the existing headless helpers for pixel checks, and use real OS checks for system accessibility and IME. For new GML compatibility behavior, put the minimal generated or original fixture alongside the test. Use the existing GPL corpus in its designated paths only.
- Use virtual time, fixture fonts, explicit theme and scale, and event sequences. Compare state and geometry first. For pixel snapshots, record renderer and tolerance. Use benchstat or equivalent repeated measurements for timing changes. Keep hard time gates on named machines. A skipped GPU run or a stub counts as missing evidence.
- Test names below describe the intended assertion. Reuse an equivalent existing test and extend it where possible. Only the baseline commands below refer to checks verified during roadmap preparation.

```sh
go test ./script/gml -run '^TestParityGMLActivationUpdatesAccessibleStatus$'
go test ./core ./ui ./script/gml -run 'Binding|Focus|Access|List|TextArea'
```

Read [ui/ui.go](../ui/ui.go), [ui/element.go](../ui/element.go), [core/property.go](../core/property.go), [script/gml/doc.go](../script/gml/doc.go), [ui/access.go](../ui/access.go), and the [GML ledger](../script/gml/check/REVIEW-STATUS.tsv). The activation contract test demonstrates the existing markup-to-accessibility path without a GPU. Existing virtual lists, scoped themes, scrollbars and headless input should be reused.

## P0 · Make parity observable

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| UI-01 | — | Choose a small reference corpus that covers a settings form, overlay/menu, virtual list, editable text and a bound animated panel. Pin the Qt version and record which Go/GML examples are paired. | Every case lists its initial state, inputs, observable outputs, Qt version, fixture font and feature scope. Record the current result for each. |
| UI-02 | UI-01 | Define a replay result with named checkpoints for focus, selection, visible rows, accessible names and relevant bounds. Extend the shell's existing script path to produce it. | Replaying the same fixture twice gives the same semantic result and checkpoint order. A changed focus expectation fails clearly. |
| UI-03 | UI-01 | Add an optional Qt runner for those same cases using Qt Test or existing comparison scripts. Capture a single pinned configuration first. | One passing and one intentionally failing case show a readable behavioral diff. Default Go tests work without the Qt toolchain. |
| UI-04 | UI-02 | Add a compact stress fixture for idle redraw, scrolling an indexed 10k-row list, editing text and resizing the outliner. Expose build, layout, paint and presented frame counts. | `BenchmarkParityListScroll` reports allocations and visible rows with fixed data. An idle run records no redraw work after settling in the event-driven profile. |
| UI-05 | UI-02 | Add the selected GML fixture and the direct Go settings/outliner fixture to existing native headless smoke. Use small CPU-only semantic checks in routine CI. | CI artifacts identify the failing fixture and checkpoint. Tests require neither a network connection nor an interactive display for these paths. |
| UI-06 | UI-01 | Publish the supported GML import/type/behavior matrix for the selected corpus and document how to add acceptance cases. | Every supported row points to a test or replay. Experimental and unsupported rows are marked explicitly. |

P0 exits when an agent can run semantic replay locally, reproduce the reference comparison when Qt is installed, and measure the starting workload.

## P1 · Make controls reliable for the game and editor

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| UI-07 | UI-02 | Exercise focus traversal through editable controls and nested groups. Repair Tab, Shift+Tab and focus preservation across rebuilds where the fixture differs. | Focus visits each enabled control in order, skips disabled/hidden controls, and survives a reorder by stable identity. |
| UI-08 | UI-07 | Verify modal focus ownership and restore focus on dismiss. Exercise nested popup Escape and outside clicks with explicitly defined event consumption. | Escape closes one layer, selection fires once, and outside clicks do not activate a control behind a modal. |
| UI-09 | UI-07 | Add reusable scoped actions and key bindings for tools using existing key routing. Supply an editor command and a conflicting text-entry binding. | Focused text entry retains text commands. An ancestor action runs once when the child declines it. Rebinding releases the old shortcut. |
| UI-10 | UI-07 | Add directional controller focus for HUD and settings with confirm/cancel. Reuse focus and action dispatch. | Injected D-pad input changes focus predictably, skips disabled entries, and confirm uses the same activation path as a click. |
| UI-11 | UI-02 | Stabilize pointer press, move and release across view rebuilds and removal. Exercise pointer cancellation and drag outside a viewport. | Same item receives release after reordering. Removed captured item receives cancellation and fires no click. |
| UI-12 | UI-11 | Complete an outliner drag/drop reorder path with stable row identity and keyboard equivalent at the app level. | Move preserves selection and expansion. Cancelling drag has no effect. Keyboard move produces the same model order. |
| UI-13 | UI-04 | Verify virtual-list identity, editable row state and selection through inserts, deletes and variable row heights. | Selected row follows its key, only viewport plus overscan is built, and a height change above the viewport follows the agreed scroll-anchor behavior. |
| UI-14 | UI-02 | Add committed-text editing fixtures around caret, range selection, paste and clipboard hooks. Reuse `InputState`. | A multi-code-point edit replaces exactly the selected range, copy returns displayed selection, and password copy follows the documented policy. |
| UI-15 | UI-14 | Implement undo/redo transactions shared by single- and multiline controls. Group contiguous typing and treat paste/composition commit as explicit transactions. | Undo restores content and selection, redo restores the edit, and a new edit clears redo. Clipboard and change handlers fire only when applicable. |
| UI-16 | UI-02 | Make GML hot-reload acceptance explicit for valid, invalid, and corrected revisions. Preserve supported host-owned properties and surface source locations. | Invalid source leaves the last usable view active. Fixing source mounts the new view once. A host-owned setting survives the cycle. |
| UI-17 | UI-06 | Use the parser/type metadata to report unknown types, unknown members and bad handler names with file, line and column. Start with opt-in strict validation. | Table-driven tests assert diagnostic codes and locations in nested components and imports. Existing lenient hosts retain their mode. |
| UI-18 | UI-06 | Cover QML binding lifetimes with replay for conditional dependencies, imperative overwrite, destruction and re-instantiation. Reuse core bindings. | Inactive branches stop invalidating, imperative assignment breaks the intended binding, and removed delegates stop receiving updates. |
| UI-19 | UI-02, UI-08, UI-10, UI-13 | Add a shared HUD/settings/outliner reference app with a Go view and targeted GML equivalents. Use the same model and semantic checkpoints. | Pause, controller navigation, changing a setting and selecting an outliner item pass replay. The app runs from a clean checkout without fetched media. |

P1 exits when the app works with mouse, keyboard and controller, its editor list survives model changes, and both authoring paths pass the agreed scenarios.

## P2 · Accessibility, international text and authoring

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| UI-20 | UI-07, UI-13 | Expose stable accessibility IDs and semantic focus, value and structure changes across rebuilds. Reuse `AccessTree` and its activation API. | Fake bridge sees one ordered notification per semantic change and none on equivalent redraw. IDs follow a moved row. |
| UI-21 | UI-20 | Implement the Windows UI Automation provider for window, button, checkable control, slider and text entry. Keep platform bindings in the platform-facing layer. | Provider tests verify name, role, value and activate routing. Inspect and activate the actual window with a Windows screen reader or automation client. |
| UI-22 | UI-20 | Mirror the same subset into a browser accessibility tree and synchronize focus, actions and live status. | A real browser exposes the nodes in its accessibility tree and runs one scripted activation without duplicate focus or keyboard events. |
| UI-23 | UI-20 | Add Linux AT-SPI support once the first real bridge establishes shared event requirements. | The native app exposes correct focus and checked state through AT-SPI. Activating the control updates Go state once. |
| UI-24 | UI-14 | Define grapheme boundaries for caret movement, deletion and selection. Use a pinned Unicode test fixture and include composed accents and emoji sequences. | Left/right traverse graphemes. Backspace and Delete do not split a cluster. Hit tests round-trip legal boundaries. |
| UI-25 | UI-24 | Add shaping and font fallback for one complex-script fixture and mixed-direction text. Share shaped runs between measuring, painting and caret mapping. | Known run ordering and cluster mapping pass with pinned fonts. Bounds, selection highlights and caret map to the same run. |
| UI-26 | UI-24 | Define composition start/update/commit/cancel events and transient preedit state. Wire the first Windows or browser backend, then port the other. | Synthetic composition tests show transient preedit and one commit or cancellation. Real IME tests cover candidate positioning, focus loss and one undo transaction. |
| UI-27 | UI-25 | Verify translated GML controls through language switching, placeholders, fallback and layout direction. Reuse `SetTranslator`. | A selected setting retains identity across locale change. Mixed Arabic/Latin text fits or elides predictably, and a missing translation falls back consistently. |
| UI-28 | UI-17 | Wrap diagnostics in a repository CLI usable in CI. Provide a machine-readable output mode and a small fixture directory. | Exit status changes for real errors and JSON preserves locations. A valid fixture emits zero errors. |
| UI-29 | UI-04 | Add a trace view or export of dirty binding, view build, layout, paint and present. Associate rows with a meaningful view or source location when available. | One fixture can distinguish a property-triggered rebuild from damage-only paint. Tracing off has a measured overhead baseline. |
| UI-30 | UI-19, UI-21, UI-25, UI-26 | Publish a reference acceptance run on the first native platform with mouse, keyboard, controller, IME and screen reader. | CI covers the semantic cases and a manual artifact records OS/tool versions and remaining differences. No missed acceptance case is counted as passed. |

## P3 · Extend from measured needs

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| UI-31 | UI-29 | Optimize the costliest measured list or binding path while preserving invalidation and event behavior. | Comparable before/after runs show the effect on tail latency, work counts and allocations. Replay stays green. |
| UI-32 | UI-16, UI-28 | Add editor diagnostics integration through the existing tooling surface. Start with live problems and go-to-source. | Editing an invalid binding updates one diagnostic and opening it lands on the correct span. |
| UI-33 | UI-06, UI-18 | Expand QML coverage one behavior family at a time. Start with the highest-use uncovered family from the ledger. | Each family includes reference input, behavior expectations and passing regressions. Update the matrix before widening compatibility claims. |
| UI-34 | UI-25 | Add rich text or richer editor primitives where required by the reference app. Begin with styled inline spans and hit testing. | Styled content wraps and maps links and selections correctly across lines. Plain text behavior is unchanged. |
| UI-35 | UI-04, UI-19 | Run the matched GPUI and Qt workloads on a named machine. Record responsiveness, idle redraw, list work and gaps in behavior. | Publish repeatable commands, build IDs, p50/p95/p99 where meaningful, and fixture limitations. Use the results to reprioritize the next tickets. |

## References

[Qt Quick Controls](https://doc.qt.io/qt-6/qtquickcontrols-index.html) · [Qt Quick scene graph](https://doc.qt.io/qt-6/qtquick-visualcanvas-scenegraph.html) · [Qt accessibility](https://doc.qt.io/qt-6/accessible-qtquick.html) · [qmllint](https://doc.qt.io/qt-6/qtqml-tooling-qmllint.html) · [GPUI architecture](https://github.com/zed-industries/zed/blob/main/crates/gpui/README.md) · [GPUI example workloads](https://github.com/zed-industries/zed/blob/main/crates/gpui/examples/README.md)
