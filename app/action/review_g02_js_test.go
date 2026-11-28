package action

import (
	"syscall/js"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

func reviewWebWindow(t *testing.T) (*app.Window, js.Value, js.Value, func(js.Value, string, map[string]any)) {
	t.Helper()
	global := js.Global()
	if global.Get("document").Truthy() {
		t.Skip("the test supplies a DOM fixture in a standalone wasm runner")
	}
	object := global.Get("Object")
	eventTarget := global.Get("EventTarget")
	doc, canvas, window := eventTarget.New(), eventTarget.New(), eventTarget.New()
	canvas.Set("style", object.New())
	findCanvas := js.FuncOf(func(js.Value, []js.Value) any { return canvas })
	t.Cleanup(findCanvas.Release)
	doc.Set("getElementById", findCanvas)

	savedDoc, savedListen := global.Get("document"), global.Get("addEventListener")
	global.Set("document", doc)
	global.Set("addEventListener", window.Get("addEventListener").Call("bind", window))
	t.Cleanup(func() {
		global.Set("document", savedDoc)
		global.Set("addEventListener", savedListen)
	})
	win, err := app.NewWindow(app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dispatch := func(target js.Value, name string, fields map[string]any) {
		event := global.Get("Event").New(name)
		object.Call("assign", event, js.ValueOf(fields))
		target.Call("dispatchEvent", event)
	}
	return win, canvas, window, dispatch
}

func TestReviewG02WebFocusBlipClearsMouseButton(t *testing.T) {
	win, canvas, window, dispatch := reviewWebWindow(t)
	m := NewMap()
	m.Bind("fire", MouseButton(1))
	update := func() {
		m.Update(Input{Keys: win.KeyEvents(), Mouse: win.MouseEvents(), Focused: win.Focused()})
	}

	mouse := map[string]any{"button": 0, "offsetX": 5, "offsetY": 5, "shiftKey": false, "ctrlKey": false}
	dispatch(canvas, "mousedown", mouse)
	update()
	check(t, "press", m, "fire", edge{true, true, false})

	dispatch(window, "blur", nil)
	dispatch(js.Global().Get("EventTarget").New(), "mouseup", mouse)
	dispatch(window, "focus", nil)
	update()
	check(t, "release outside the canvas during blur", m, "fire", edge{false, false, true})
	update()
	check(t, "quiet after refocus", m, "fire", edge{})
	dispatch(canvas, "mousedown", mouse)
	update()
	check(t, "fresh press", m, "fire", edge{true, true, false})
}

func TestReviewG02WebBlurDoesNotClickControl(t *testing.T) {
	win, canvas, window, dispatch := reviewWebWindow(t)
	clicks := 0
	view := ui.New(nil, nil, func() ui.Element {
		return ui.Div().Size(50, 50).OnClick(func() { clicks++ })
	})
	view.Layout(100, 100)
	mouse := map[string]any{"button": 0, "offsetX": 5, "offsetY": 5, "shiftKey": false, "ctrlKey": false}
	dispatch(canvas, "mousedown", mouse)
	view.Mouse(win.MouseEvents())
	dispatch(window, "blur", nil)
	view.Mouse(win.MouseEvents())
	if clicks != 0 {
		t.Fatalf("blur activated the control %d time(s)", clicks)
	}
}
