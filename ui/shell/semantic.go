//go:build linux || windows

package shell

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// A semantic replay (roadmap UI-02) plays an interaction script against a
// page with no GPU and records what the page means at named checkpoints:
// which control has focus, what is selected, and the text, value, bounds
// and visibility of every element the page names (objectName). It is the
// state-first counterpart of RunScript's screenshots: two runs of the same
// script give the same result, and a result can be compared with an
// expected one field by field.
//
// Time is virtual. After each step the page settles for Settle of
// animation time in 60 Hz frames (`wait MS` adds MS), so a run does not
// depend on how fast the machine is.

// SemanticOptions configures SemanticReplay.
type SemanticOptions struct {
	Width, Height int
	// Settle is the animation time that passes after every step: the
	// 700 ms the generated QtTest case waits, unless set.
	Settle time.Duration
}

// Semantic is a replay's result: its checkpoints in order.
type Semantic struct {
	Checkpoints []Checkpoint `json:"checkpoints"`
}

// Checkpoint is the page's semantic state at one point of a script.
type Checkpoint struct {
	Name string `json:"name"` // the checkpoint's NAME, or "NN <step line>" when the script names none
	Step int    `json:"step"` // how many steps had run
	// Focus is the focused control as `role "name"`, with `#objectName`
	// when it has one; empty when nothing has focus.
	Focus    string        `json:"focus"`
	Selected []string      `json:"selected,omitempty"` // selected items, `role "name"`
	Objects  []ObjectState `json:"objects,omitempty"`  // named elements, in tree order
}

// ObjectState is one named element at a checkpoint.
type ObjectState struct {
	Name string `json:"name"`
	// Role and Label are its accessibility role and resolved name, for an
	// element that describes itself to assistive technology.
	Role    string     `json:"role,omitempty"`
	Label   string     `json:"label,omitempty"`
	Text    string     `json:"text,omitempty"`
	Value   string     `json:"value,omitempty"`
	Bounds  [4]float32 `json:"bounds"` // x, y, w, h, to 1/100 px
	Visible bool       `json:"visible"`
	Focused bool       `json:"focused,omitempty"`
}

// SemanticReplay plays script (text, or @file) against the page view
// builds and returns its checkpoints. The page as it opens is checkpoint
// "initial". A script with `checkpoint NAME` steps records there; one
// without records after every step.
func SemanticReplay(view func() ui.Element, script string, o SemanticOptions) (*Semantic, error) {
	if strings.HasPrefix(script, "@") {
		b, err := os.ReadFile(script[1:])
		if err != nil {
			return nil, err
		}
		script = string(b)
	}
	steps, err := ParseScript(script)
	if err != nil {
		return nil, err
	}
	if o.Width <= 0 || o.Height <= 0 {
		return nil, fmt.Errorf("shell: semantic replay needs a size, got %dx%d", o.Width, o.Height)
	}
	if o.Settle <= 0 {
		o.Settle = 700 * time.Millisecond
	}
	named := false
	for _, s := range steps {
		if s.checkpoint != "" {
			named = true
		}
	}
	core.SetVirtualClock(true)
	defer core.SetVirtualClock(false)
	u := ui.New(nil, nil, view)
	w, h := float32(o.Width), float32(o.Height)
	// Each frame of the settle advances the clock, lays out, and runs the
	// UI's idle pointer frame (u.Mouse(nil)), the way a live loop does:
	// press-and-hold and similar timers fire on the replay's clock.
	settle := func(d time.Duration) {
		const frame = time.Second / 60
		u.Layout(w, h)
		u.Mouse(nil)
		for t := time.Duration(0); t < d; t += frame {
			core.TickAnimations(min(frame, d-t))
			u.Layout(w, h)
			u.Mouse(nil)
		}
	}
	res := &Semantic{}
	settle(o.Settle)
	res.Checkpoints = append(res.Checkpoints, capture(u, "initial", 0))
	for i, s := range steps {
		s.run(u)
		settle(o.Settle + s.wait)
		switch {
		case s.checkpoint != "":
			res.Checkpoints = append(res.Checkpoints, capture(u, s.checkpoint, i+1))
		case !named:
			res.Checkpoints = append(res.Checkpoints, capture(u, fmt.Sprintf("%02d %s", i+1, s.line), i+1))
		}
	}
	return res, nil
}

func capture(u *ui.UI, name string, step int) Checkpoint {
	cp := Checkpoint{Name: name, Step: step}
	objs := u.Objects()
	var walk func(n *ui.AccessNode)
	labels := map[string]int{}
	var count func(n *ui.AccessNode)
	count = func(n *ui.AccessNode) {
		labels[describe(n)]++
		for _, c := range n.Children {
			count(c)
		}
	}
	tree := u.AccessTree()
	count(tree)
	walk = func(n *ui.AccessNode) {
		if n.Focused && cp.Focus == "" {
			cp.Focus = describe(n)
			// When its role and name do not single it out (two "Edit"
			// buttons), the focus identity the page gave it does — not a
			// generated one ("__el7"), which says nothing stable.
			if id := u.FocusedID(); labels[cp.Focus] > 1 && id != "" && !strings.HasPrefix(id, "__") {
				cp.Focus += " @" + id
			}
		}
		if n.Selected {
			cp.Selected = append(cp.Selected, describe(n))
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tree)
	for _, o := range objs {
		s := ObjectState{
			Name: o.Name, Text: o.Text, Value: o.Value, Visible: o.Visible, Focused: o.Focused,
			Bounds: [4]float32{r100(o.Bounds.X), r100(o.Bounds.Y), r100(o.Bounds.W), r100(o.Bounds.H)},
		}
		if o.Access != nil {
			s.Role, s.Label = o.Access.Role.String(), o.Access.Name
		}
		cp.Objects = append(cp.Objects, s)
		// The focused control's own name, when the page gave it one: the
		// element itself, not one that merely describes the same way. A
		// named control with no accessibility node is identified by the
		// name alone.
		if o.HasFocus {
			if cp.Focus != "" {
				cp.Focus += " "
			}
			cp.Focus += "#" + o.Name
		}
	}
	// A focused control with neither an accessibility node nor a name is
	// still focus: it is identified by its place in the tab order, so a
	// checkpoint tells it from no focus at all (and from another such
	// control).
	if cp.Focus == "" {
		if i := u.FocusIndex(); i >= 0 {
			cp.Focus = fmt.Sprintf("tab-stop %d", i)
		}
	}
	return cp
}

func describe(n *ui.AccessNode) string {
	return fmt.Sprintf("%s %q", n.Role, n.Name)
}

func r100(v float32) float32 { return float32(math.Round(float64(v)*100) / 100) }

// Diff compares r with want and describes the first difference, naming
// the checkpoint and both values; "" when they are equal.
func (r *Semantic) Diff(want *Semantic) string {
	for i := 0; i < max(len(r.Checkpoints), len(want.Checkpoints)); i++ {
		if i >= len(r.Checkpoints) {
			return fmt.Sprintf("checkpoint %d %q is missing (the run recorded %d)", i, want.Checkpoints[i].Name, len(r.Checkpoints))
		}
		if i >= len(want.Checkpoints) {
			return fmt.Sprintf("checkpoint %d %q was not expected (want %d checkpoints)", i, r.Checkpoints[i].Name, len(want.Checkpoints))
		}
		g, w := r.Checkpoints[i], want.Checkpoints[i]
		at := fmt.Sprintf("checkpoint %d %q (after step %d)", i, w.Name, w.Step)
		switch {
		case g.Name != w.Name || g.Step != w.Step:
			return fmt.Sprintf("checkpoint %d is %q after step %d, want %q after step %d", i, g.Name, g.Step, w.Name, w.Step)
		case g.Focus != w.Focus:
			return fmt.Sprintf("%s: focus is %s, want %s", at, orNone(g.Focus), orNone(w.Focus))
		case strings.Join(g.Selected, "; ") != strings.Join(w.Selected, "; "):
			return fmt.Sprintf("%s: selected %q, want %q", at, g.Selected, w.Selected)
		}
		for j := 0; j < max(len(g.Objects), len(w.Objects)); j++ {
			if j >= len(g.Objects) {
				return fmt.Sprintf("%s: object %d %q is missing", at, j, w.Objects[j].Name)
			}
			if j >= len(w.Objects) {
				return fmt.Sprintf("%s: object %d %q was not expected", at, j, g.Objects[j].Name)
			}
			if g.Objects[j] != w.Objects[j] {
				return fmt.Sprintf("%s: object %d %q is %s, want %s", at, j, w.Objects[j].Name, g.Objects[j], w.Objects[j])
			}
		}
	}
	return ""
}

func orNone(s string) string {
	if s == "" {
		return "nothing"
	}
	return s
}

func (o ObjectState) String() string {
	s := fmt.Sprintf("{text %q", o.Text)
	if o.Value != "" {
		s += fmt.Sprintf(" value %q", o.Value)
	}
	if o.Role != "" {
		s += fmt.Sprintf(" %s %q", o.Role, o.Label)
	}
	s += fmt.Sprintf(" bounds %v visible %v", o.Bounds, o.Visible)
	if o.Focused {
		s += " focused"
	}
	return s + "}"
}

// JSON encodes the result for golden files: a checkpoint's header on one
// line, then one line per object.
func (r *Semantic) JSON() []byte {
	var b strings.Builder
	b.WriteString("{\"checkpoints\": [")
	for i, c := range r.Checkpoints {
		if i > 0 {
			b.WriteByte(',')
		}
		objs := c.Objects
		c.Objects = nil
		head, _ := json.Marshal(c)
		b.WriteString("\n ")
		b.Write(head[:len(head)-1])
		b.WriteString(`,"objects":[`)
		for j, o := range objs {
			if j > 0 {
				b.WriteByte(',')
			}
			line, _ := json.Marshal(o)
			b.WriteString("\n  ")
			b.Write(line)
		}
		b.WriteString("]}")
	}
	b.WriteString("\n]}\n")
	return []byte(b.String())
}

// ReadSemantic decodes a result written by JSON.
func ReadSemantic(b []byte) (*Semantic, error) {
	var r Semantic
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("shell: semantic result: %w", err)
	}
	return &r, nil
}
