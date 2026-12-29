package md

import (
	"maps"
	"slices"
	"strings"
)

// refDef is a link reference definition as it is written.
type refDef struct {
	key, src string
	again    bool // the label has one already, which counts
}

// refer notes that a link uses a definition.
func (p *parser) refer(label string) {
	if p.used == nil {
		p.used = map[string]bool{}
	}
	p.used[normLabel(label)] = true
}

// unseen is Document.Unseen: first what the tree does not have either.
func (p *parser) unseen() (out []string) {
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	for _, d := range p.defs {
		if d.again || !p.used[d.key] {
			add(d.src)
		}
	}
	for _, s := range p.dropped {
		add(s)
	}
	for _, k := range slices.Sorted(maps.Keys(p.notes)) {
		if n := p.notes[k]; n.Start == 0 {
			add("[^" + n.Label + "]: " + written(n))
		}
	}
	Walk(p.doc.node, func(n *Node) bool {
		switch n.Kind {
		case CodeBlock:
			lang, more, _ := strings.Cut(strings.TrimSpace(n.Info), " ")
			if len(lang) > 20 { // no language
				more = n.Info
			}
			add(more)
		case Link, Image:
			add(n.Title)
			if n.Kind == Link && !shows(n) {
				add(n.Dest)
			}
		}
		return true
	})
	return out
}

// shows: a link has something to click on.
func shows(n *Node) (yes bool) {
	Walk(n, func(c *Node) bool {
		yes = yes || c.Kind == Image || c.Kind == HTMLInline || (c.Kind == Text || c.Kind == Code) && strings.TrimSpace(c.Text) != ""
		return !yes
	})
	return yes
}

// written is the text of a block whose inlines are not parsed.
func written(n *Node) string {
	var lines []string
	Walk(n, func(c *Node) bool {
		if c.Text != "" {
			lines = append(lines, c.Text)
		}
		return true
	})
	return strings.Join(lines, "\n")
}
