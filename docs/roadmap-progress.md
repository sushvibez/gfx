# Roadmap progress

The ledger of the implement → review → fix loop over
[roadmap-godot-unreal.md](roadmap-godot-unreal.md) (`G-*`, `G2-*`, `G3-*`)
and [roadmap-gpui-qml.md](roadmap-gpui-qml.md) (`UI-*`). At most one ticket is in
review while the next one is being implemented. Fixes to a ticket in
`changes` come before new work. Two agents take part:

- **Implementer** (Claude Code) takes the next ticket in the queue, lands it
  as one commit with its acceptance tests, runs the checks, and sets the
  row to `review` with the commit hash.
- **Reviewer** (SOL) reviews that commit on its own. It never edits code.
  It writes `.loop/review-<ID>-r<N>.md`, which is gitignored, and sets the
  row to `approved` or `changes`.

On `changes` the implementer fixes the findings in a new commit, adds
that hash to the row, bumps the round, and sets `review` again. On
`approved` it takes the next ticket. A finding the implementer disagrees
with gets an answer in `.loop/reply-<ID>-r<N>.md` instead of a fix, and the
reviewer decides in the next round.

Statuses are `queued`, `implementing`, `review`, `changes`, `approved`
and `blocked`. A blocked ticket names its reason in Notes, and the loop
moves to the next unblocked ticket.

## Review file format

```markdown
# Review <ID> round <N>, commit <hash>
Verdict: APPROVE | CHANGES

## Findings
1. [blocker|major|minor|nit] path/file.go:123: what is wrong, the scenario that shows it, what would satisfy it.

## Acceptance check
For each acceptance sentence of the ticket: met / not met / not evidenced, and why.
```

`blocker` and `major` findings must be fixed before approval. `minor` and
`nit` findings are fixed or answered in a reply.

## Queue

The engine track's P0 and the UI track's P0 run interleaved. After that
the order is P1 shared, 2D, UI P1 and 3D, with each ticket's dependencies
respected. The queue is reordered only here, with a line in Notes.

| ID | Status | Round | Commits | Notes |
| --- | --- | --- | --- | --- |
| G-01 | review | 1 | a0153e5 | `core.FixedStep`: integer-nanosecond fixed-step clock, alpha, catch-up cap, pause, Dropped |
| G-02 | queued | | | input action map |
| UI-01 | queued | | | reference corpus |
| G-03 | queued | | | tick-indexed replay (needs G-01, G-02) |
| UI-02 | queued | | | semantic replay checkpoints |
| G-07 | queued | | | content IDs and manifests |
| G2-01 | queued | | | 2D transforms and orthographic camera |
| G2-07 | queued | | | physics/p2 queries |
| UI-06 | queued | | | GML support matrix |
| G-04 | queued | | | frame telemetry |
| UI-07 | queued | | | focus traversal |
| G-05 | queued | | | FPS benchmark route |
| G-10 | queued | | | versioned scene data |
| G2-02 | queued | | | atlas sprites |
| UI-04 | queued | | | stress fixture and counters |
