package gml

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// Binding lifetimes (roadmap UI-18): a scripted replay over one document
// that counts every evaluation of each binding (through the host function
// tick) while the host changes properties frame by frame.

const lifetimeDoc = `
Item {
    id: root
    width: 240; height: 240
    property bool useA: true
    property int a: 1
    property int b: 10
    property int pick: useA ? tick("pick", a) : tick("pick", b)
    property int follow: a * 2
    property bool doBreak: false
    onDoBreakChanged: follow = 99
    property bool doRebind: false
    onDoRebindChanged: follow = Qt.binding(function() { return a * 3 })
    property bool dropX: false
    onDropXChanged: rows.remove(0)
    property bool addX: false
    onAddXChanged: rows.append({ name: "x" })

    ListModel { id: rows; ListElement { name: "x" } ListElement { name: "y" } }

    Column {
        Text { objectName: "branch"; text: root.useA ? tick("text", root.a) : tick("text", root.b) }
        Text { objectName: "follow"; text: "f" + root.follow }
        Repeater {
            model: rows
            delegate: Text {
                objectName: "row-" + name
                property int seen: root.a
                onSeenChanged: tick("changed-" + name, 0)
                text: name + tick("row-" + name, root.a)
            }
        }
    }
}`

type lifetimeRun struct {
	t     *testing.T
	d     *Document
	u     *ui.UI
	count map[string]int
}

func newLifetimeRun(t *testing.T) *lifetimeRun {
	r := &lifetimeRun{t: t, count: map[string]int{}}
	env := NewEnv()
	env.Func("tick", func(name string, v float64) float64 { r.count[name]++; return v })
	d, err := LoadString(lifetimeDoc, env)
	if err != nil {
		t.Fatalf("LoadString: %v", err)
	}
	r.d = d
	r.u = ui.New(nil, nil, d.View())
	r.frames(3)
	return r
}

// frames lays out n frames (bindings settle over successive frames).
func (r *lifetimeRun) frames(n int) {
	for i := 0; i < n; i++ {
		r.u.Layout(240, 240)
	}
}

// step sets a document property, settles, and returns the evaluations
// each counter made during the step.
func (r *lifetimeRun) step(name string, v any) map[string]int {
	before := map[string]int{}
	for k, n := range r.count {
		before[k] = n
	}
	if !r.d.SetProperty(name, v) {
		r.t.Fatalf("SetProperty(%s)", name)
	}
	r.frames(4)
	delta := map[string]int{}
	for k, n := range r.count {
		if n != before[k] {
			delta[k] = n - before[k]
		}
	}
	return delta
}

func (r *lifetimeRun) text(name string) string {
	var out []string
	for _, o := range r.u.Objects() {
		if o.Name == name {
			out = append(out, o.Text)
		}
	}
	return strings.Join(out, "|")
}

func (r *lifetimeRun) rows() string {
	var out []string
	for _, o := range r.u.Objects() {
		if strings.HasPrefix(o.Name, "row-") {
			out = append(out, o.Text)
		}
	}
	return strings.Join(out, ",")
}

// TestBindingLifetimeConditionalDependencies: a binding depends on the
// branch it took last. Changing the inactive branch's input evaluates
// nothing; the active one re-evaluates; switching the condition moves the
// dependency.
func TestBindingLifetimeConditionalDependencies(t *testing.T) {
	r := newLifetimeRun(t)
	if got := r.text("branch"); got != "1" {
		t.Fatalf("branch text %q", got)
	}
	if d := r.step("b", 11); d["pick"] != 0 || d["text"] != 0 {
		t.Errorf("changing the inactive b evaluated pick %d, text %d times", d["pick"], d["text"])
	}
	if d := r.step("a", 2); d["pick"] != 1 || d["text"] != 1 {
		t.Errorf("changing the active a evaluated pick %d, text %d times (want 1 each)", d["pick"], d["text"])
	}
	if d := r.step("useA", false); d["pick"] != 1 || d["text"] != 1 {
		t.Errorf("switching the branch evaluated pick %d, text %d times", d["pick"], d["text"])
	}
	if got := r.d.Property("pick"); fmt.Sprint(got) != "11" {
		t.Errorf("pick = %v after the switch, want b's 11", got)
	}
	if d := r.step("a", 3); d["pick"] != 0 || d["text"] != 0 {
		t.Errorf("a is inactive now, but changing it evaluated pick %d, text %d times", d["pick"], d["text"])
	}
	if d := r.step("b", 12); d["pick"] != 1 || d["text"] != 1 {
		t.Errorf("changing the now active b evaluated pick %d, text %d times", d["pick"], d["text"])
	}
	if got := r.text("branch"); got != "12" {
		t.Errorf("branch text %q, want 12", got)
	}
}

// TestBindingLifetimeImperativeOverwrite: assigning a bound property in a
// handler replaces its binding (later changes to its inputs leave it
// alone); Qt.binding installs a new binding that follows its inputs.
func TestBindingLifetimeImperativeOverwrite(t *testing.T) {
	r := newLifetimeRun(t)
	r.step("a", 4)
	if got := r.text("follow"); got != "f8" {
		t.Fatalf("follow %q before the overwrite, want f8", got)
	}
	r.step("doBreak", true)
	if got := r.text("follow"); got != "f99" {
		t.Fatalf("follow %q after the assignment, want f99", got)
	}
	r.step("a", 5)
	if got := r.text("follow"); got != "f99" {
		t.Errorf("follow %q: the broken binding still followed a", got)
	}
	r.step("doRebind", true)
	if got := r.text("follow"); got != "f15" {
		t.Errorf("follow %q after Qt.binding, want f15", got)
	}
	r.step("a", 6)
	if got := r.text("follow"); got != "f18" {
		t.Errorf("follow %q: the new binding does not follow a", got)
	}
}

// TestBindingLifetimeRemovedDelegates: a delegate removed from its view
// stops evaluating and its handlers stop firing; one created again for a
// re-added row starts fresh and receives updates.
func TestBindingLifetimeRemovedDelegates(t *testing.T) {
	r := newLifetimeRun(t)
	if got := r.rows(); got != "x1,y1" {
		t.Fatalf("rows %q", got)
	}
	d := r.step("a", 2)
	if d["row-x"] != 1 || d["row-y"] != 1 || d["changed-x"] != 1 || d["changed-y"] != 1 {
		t.Errorf("live delegates on a change: %v", d)
	}
	r.step("dropX", true)
	if got := r.rows(); got != "y2" {
		t.Fatalf("rows %q after removing x", got)
	}
	d = r.step("a", 3)
	if d["row-x"] != 0 || d["changed-x"] != 0 {
		t.Errorf("the removed delegate x still received the change: %v", d)
	}
	if d["row-y"] != 1 || d["changed-y"] != 1 {
		t.Errorf("the remaining delegate y missed the change: %v", d)
	}
	r.step("addX", true)
	if got := r.rows(); got != "y3,x3" {
		t.Fatalf("rows %q after adding x back", got)
	}
	d = r.step("a", 4)
	if d["row-x"] != 1 || d["changed-x"] != 1 || d["row-y"] != 1 || d["changed-y"] != 1 {
		t.Errorf("after re-instantiation each delegate takes the change once: %v", d)
	}
	if got := r.rows(); got != "y4,x4" {
		t.Errorf("rows %q, want y4,x4", got)
	}
}
