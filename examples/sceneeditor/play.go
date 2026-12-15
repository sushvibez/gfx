//go:build linux || windows || js

package main

import (
	"errors"
	"fmt"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/play"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// The viewport shows a play.Scene: while editing, the preview, which edits
// write to along with the document; while playing, a scene made from a copy
// of the document, which nothing writes back from.

// Drawer is told of each scene the editor makes, before anything is added
// to it, so it can handle the component types it draws (play.NewDrawing). It
// returns what to call when the editor is done with the scene, after the
// scene's nodes are removed. Nil if there is nothing to do.
type Drawer func(s *play.Scene) (release func())

// errPlaying refuses an edit while the document is being played.
var errPlaying = errors.New("sceneeditor: stop playing to edit")

// running is the scene being played.
type running struct {
	scene   *play.Scene
	roots   []content.ID
	release func()
	time    float32 // seconds played
}

// SetDrawer sets what draws the editor's scenes and makes the preview again
// for it.
func (e *Editor) SetDrawer(d Drawer) error {
	e.drawer = d
	return e.rebuild()
}

// instantiate makes a play.Scene of a document with the scenes it instances.
// A preview with no sun of its own gets the editor's (an editor light, which
// the document does not hold and a game would not have).
func (e *Editor) instantiate(doc *scenefile.Doc, lib map[content.ID]*scenefile.Doc, preview bool) (*play.Scene, []content.ID, func(), error) {
	s := play.New(func(id content.ID) (*scenefile.Doc, error) {
		if d, ok := lib[id]; ok {
			return d, nil
		}
		return nil, fmt.Errorf("scene %s is not in the library", id)
	})
	var release func()
	if e.drawer != nil {
		release = e.drawer(s)
	}
	docs := []*scenefile.Doc{doc}
	if preview && !hasSun(doc, lib) {
		docs = append(docs, editorSun)
	}
	var roots []content.ID
	for _, d := range docs {
		if err := s.Add(d, content.ID{}); err != nil {
			drop(s, roots, release)
			return nil, nil, nil, err
		}
		for _, n := range d.Nodes {
			if n.Parent.IsZero() {
				roots = append(roots, n.ID)
			}
		}
	}
	return s, roots, release, nil
}

// drop removes a scene's nodes, so their parts let go of what they hold,
// then lets the drawer go.
func drop(s *play.Scene, roots []content.ID, release func()) {
	for _, id := range roots {
		s.Remove(id)
	}
	if release != nil {
		release()
	}
}

func (e *Editor) dropPreview() {
	if e.preview != nil {
		drop(e.preview, e.roots, e.undraw)
		e.preview, e.roots, e.undraw = nil, nil, nil
	}
}

// Close lets go of the editor's scenes.
func (e *Editor) Close() {
	e.Stop()
	e.dropPreview()
}

// Play plays a copy of the document. The viewport shows it until Stop.
func (e *Editor) Play() error {
	if e.run != nil {
		return nil
	}
	e.EndDrag()
	doc, err := copyDoc(e.Doc)
	if err != nil {
		return err
	}
	lib := map[content.ID]*scenefile.Doc{}
	for id, d := range e.Library {
		if lib[id], err = copyDoc(d); err != nil {
			return err
		}
	}
	s, roots, release, err := e.instantiate(doc, lib, false)
	if err != nil {
		return err
	}
	e.run = &running{scene: s, roots: roots, release: release}
	e.Status = ""
	return nil
}

// Stop throws the played copy away; the viewport shows the document again,
// as it was before Play.
func (e *Editor) Stop() {
	if e.run == nil {
		return
	}
	drop(e.run.scene, e.run.roots, e.run.release)
	e.run = nil
}

// Playing reports whether the document is being played, and for how long.
func (e *Editor) Playing() (bool, float32) {
	if e.run == nil {
		return false, 0
	}
	return true, e.run.time
}

// Step advances the played scene by dt seconds: its physics, then its parts.
// It does nothing while editing.
func (e *Editor) Step(dt float32) error {
	if e.run == nil {
		return nil
	}
	e.run.time += dt
	e.run.scene.World.Step(dt)
	return e.run.scene.Update()
}

// Shown is the scene the viewport shows: the one being played, else the
// preview.
func (e *Editor) Shown() *play.Scene {
	if e.run != nil {
		return e.run.scene
	}
	return e.preview
}

// refusePlaying says, while playing, that edits wait for Stop.
func (e *Editor) refusePlaying() bool {
	if e.run != nil {
		e.Status = errPlaying.Error()
	}
	return e.run != nil
}

// togglePlay is the Play/Stop button and its key.
func (e *Editor) togglePlay() bool {
	if e.run != nil {
		e.Stop()
		return true
	}
	if err := e.Play(); err != nil {
		e.Status = err.Error()
	}
	return true
}

// copyDoc is a document that shares nothing with d.
func copyDoc(d *scenefile.Doc) (*scenefile.Doc, error) {
	b, err := d.Encode()
	if err != nil {
		return nil, err
	}
	return scenefile.Decode(b)
}

// previewNodes looks nodes up in the preview.
type previewNodes struct{ s *play.Scene }

func (p previewNodes) Node(id content.ID) (scenefile.Node, scene.Node, bool) {
	data, ok := p.s.Data(id)
	if !ok {
		return scenefile.Node{}, scene.Node{}, false
	}
	n, _ := p.s.Node(id)
	return data, n, true
}

func (e *Editor) liveNode(id content.ID) (scenefile.Node, scene.Node, bool) {
	return previewNodes{e.preview}.Node(id)
}

// hasSun reports whether a document, or a scene it instances, has a sun.
func hasSun(doc *scenefile.Doc, lib map[content.ID]*scenefile.Doc) bool {
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		for _, c := range n.Components {
			switch l := c.(type) {
			case scenefile.Light:
				if l.Type == "sun" {
					return true
				}
			case *scenefile.Light:
				if l.Type == "sun" {
					return true
				}
			}
		}
		if inst, ok := instanceOf(n); ok && lib[inst.Scene] != nil && hasSun(lib[inst.Scene], nil) {
			return true
		}
	}
	return false
}

// editorSun lights a preview whose document has no sun.
var editorSun = &scenefile.Doc{Nodes: []scenefile.Node{{
	ID: content.PathID("sceneeditor/editor sun"), Name: "editor sun", Scale: core.V3(1, 1, 1),
	Rot:        core.QuatAxisAngle(core.V3(0, 1, 0), 0.6).Mul(core.QuatAxisAngle(core.V3(1, 0, 0), -0.9)),
	Components: []scenefile.Component{scenefile.Light{Type: "sun", Color: [3]float32{1, 1, 1}, Intensity: 2.6}},
}}}
