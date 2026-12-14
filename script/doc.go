// Package script is the scripting layer. What it holds is script/gml, the
// QML-compatible .gml markup engine (the DSL that shipped; see its package
// comment), the `gfx gen` code generator (script/gen, script/cmd/gfx) and
// the content tools (script/cmd/cook, script/cmd/package).
//
// The original strategy, XGo (formerly Go+) as the high-level language —
// compiled to Go for release builds, interpreted for development-time hot
// reload — has not been started (/DESIGN.md §6.2 status); nothing here
// uses XGo.
//
// Codegen uses only standard Go machinery (decided, see /DESIGN.md §6.2):
// it is invoked via `//go:generate gfx gen` and type-level markers are
// embedded marker types. ecs.GPUShared is the one `gfx gen` reads today;
// scene.Node3D and field metadata in `gfx:"..."` struct tags are planned.
// No custom comment dialect, no XGo fork.
//
// Blueprint-style gameplay scripting (event lifecycle + frame-synced latent
// tasks) is planned as a code-first API in the scene module and not built;
// see /DESIGN.md §6.3.
package script
