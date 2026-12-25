//go:build linux || windows || js

// Workbench is a small program on ui/workbench: the ready-made Files,
// Projects, Problems and Git windows, and three panes of its own. Swatches
// is a list, Canvas is a tab that shows the chosen swatch and mixes it with
// a neighbour in the background, Log lists what was done.
//
//	go run ./workbench [folder]
//	go run ./workbench -theme light -screenshot out.png [folder]   # headless
//
// Move the panes by their icons, headers and tabs. Nothing is saved unless
// -config names a folder for the settings and layouts.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/shell"
	"github.com/sushvibez/gfx/ui/workbench"
)

type swatch struct {
	name  string
	color uint32
}

// book is the document the three panes show.
type book struct {
	swatches []swatch
	current  int
	log      []string
	mixing   bool
}

// ---- Swatches: a list ----

type swatches struct {
	workbench.ListPane
	b *book
}

func (b *book) newSwatches(c workbench.Context) (workbench.Pane, error) {
	p := &swatches{workbench.NewListPane(c, 28), b}
	p.Rows.Build = func() []workbench.Row {
		p.Rows.Selected = b.current
		var rows []workbench.Row
		for i, s := range b.swatches {
			rows = append(rows, workbench.Row{Key: i, Icon: "swatch", IconColor: ui.RGB(s.color), Label: s.name,
				Detail: fmt.Sprintf("#%06x", s.color), Open: func() {
					b.current = i
					b.log = append(b.log, "Chose "+s.name)
				}})
		}
		return rows
	}
	return p, nil
}

func (p *swatches) View() ui.Element { return p.Rows.View(false) }

// ---- Log: a list, or what to say when there is nothing in it ----

type logPane struct {
	workbench.ListPane
	b *book
}

func (b *book) newLog(c workbench.Context) (workbench.Pane, error) {
	p := &logPane{workbench.NewListPane(c, 24), b}
	p.Rows.Build = func() []workbench.Row {
		var rows []workbench.Row
		for i, line := range b.log {
			rows = append(rows, workbench.Row{Key: i, Icon: "text", Label: line})
		}
		return rows
	}
	return p, nil
}

func (p *logPane) View() ui.Element {
	if len(p.b.log) == 0 {
		return p.Shell.Empty("Nothing done yet.", "Choose a swatch.", "", nil)
	}
	return p.Rows.View(false)
}

// Actions are buttons in the header.
func (p *logPane) Actions() []workbench.Action {
	return []workbench.Action{{Icon: "close", Tip: "Clear the log", Run: func() { p.b.log = nil; p.Shell.Redraw() }}}
}

// ---- Canvas: a tab with work in the background ----

type canvas struct {
	workbench.ListPane // its list stays empty: the pane takes no keys
	b                  *book
}

func (b *book) newCanvas(c workbench.Context) (workbench.Pane, error) {
	return &canvas{workbench.NewListPane(c, 24), b}, nil
}

func (p *canvas) View() ui.Element {
	c, s := p.Shell.Colors(), p.b.swatches[p.b.current]
	return ui.Div().Col().Grow().Gap(14).JustifyCenter().ItemsCenter().Children(
		ui.Div().Size(220, 160).Rounded(12).Bg(ui.RGB(s.color)),
		ui.Text(s.name, c.Text).SizePx(16),
		ui.Text(fmt.Sprintf("#%06x", s.color), c.Muted).SizePx(13).FontFamily(workbench.FamilyCode))
}

func (p *canvas) Actions() []workbench.Action {
	return []workbench.Action{{Icon: "plus", Tip: "Mix with the next swatch", Run: func() { p.b.mix(p.Shell) }}}
}

// Busy makes the workbench ask before it closes the tab or the window.
func (p *canvas) Busy() string {
	if p.b.mixing {
		return "A colour is being mixed."
	}
	return ""
}

// mix takes a while, on a goroutine of its own, and posts its result.
func (b *book) mix(w *workbench.Workbench) {
	if b.mixing {
		return
	}
	one, two := b.swatches[b.current], b.swatches[(b.current+1)%len(b.swatches)]
	b.mixing = true
	w.Say("Mixing " + one.name + " with " + two.name + "...")
	go func() {
		time.Sleep(2 * time.Second)
		half := one.color>>1&0x7f7f7f + two.color>>1&0x7f7f7f
		w.Post(func() {
			b.mixing = false
			b.swatches = append(b.swatches, swatch{one.name + " and " + two.name, half})
			b.current = len(b.swatches) - 1
			b.log = append(b.log, "Mixed "+one.name+" with "+two.name)
			w.Say("Mixed")
		})
	}()
}

func main() {
	theme := flag.String("theme", "", "dark or light (default: dark, or the one saved)")
	config := flag.String("config", "", "a folder to keep settings and layouts in")
	shot := flag.String("screenshot", "", "render headless to this PNG and exit")
	frames := flag.Int("frames", 0, "exit after N frames")
	flag.Parse()
	if err := run(*theme, *config, *shot, *frames, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "workbench:", err)
		os.Exit(1)
	}
}

func run(theme, config, shot string, frames int, project string) error {
	b := &book{swatches: []swatch{{"Brick", 0xb5533c}, {"Ochre", 0xc9963f}, {"Moss", 0x7c8a4a}, {"Lagoon", 0x3f8c8c}, {"Dusk", 0x5a5f9e}}}
	if err := workbench.RegisterIcon("swatch", `<path d="M4 4H16V16H4ZM7 7H13V13H7Z"/>`); err != nil {
		return err
	}
	keys := func(t workbench.Tool, seq string) workbench.Tool { t.Keys = seq; return t }
	w := workbench.New(workbench.Options{
		Name: "swatch book", Theme: theme, ConfigDir: config, Project: project, Width: 1200, Height: 760,
		Sync: shot != "", // a picture waits for the files
		Tools: []workbench.Tool{
			keys(workbench.FilesTool(), "Alt+1"),
			keys(workbench.ProjectsTool(), "Alt+2"),
			{ID: "swatches", Title: "Swatches", Icon: "swatch", Slot: dock.Right, Open: true, Keys: "Alt+3", New: b.newSwatches},
			keys(workbench.ProblemsTool(), "Alt+4"),
			keys(workbench.GitTool(), "Alt+5"),
			{ID: "log", Title: "Log", Icon: "text", Slot: dock.Bottom, Open: true, Keys: "Alt+6", New: b.newLog},
			{ID: "canvas", Title: "Canvas", Icon: "image", Open: true, New: b.newCanvas},
		},
	})
	err := w.AddCommand(workbench.Command{ID: "book.mix", Title: "Mix swatches", Icon: "plus", Keys: "Ctrl+M", Runner: true,
		Enabled: func() bool { return !b.mixing }, Run: func() { b.mix(w) }})
	if err != nil {
		return err
	}
	if shot == "" {
		o := w.WindowOptions()
		o.MaxFrames = frames
		return shell.Run(o, w.Hooks())
	}
	c, err := workbench.NewCapture(w, 1200, 760, 1)
	if err != nil {
		return err
	}
	err = c.Save(shot)
	if e := c.Close(); err == nil {
		err = e
	}
	return err
}
