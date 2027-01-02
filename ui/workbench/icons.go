package workbench

import (
	"fmt"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// The icons are original drawings: 20x20 outlines, 1.25 px strokes, one
// colour. They are in the program, so there are no files to load.
var iconBodies = map[string]string{
	"menu":     `<path d="M3 5.5H17M3 10H17M3 14.5H17"/>`,
	"notes":    `<path d="M4.500 3H15.500V12.500L11.500 17H4.500ZM15.500 12.500H11.500V17M7 6.500H13M7 9.500H13M7 12.500H9.500"/>`,
	"files":    `<path d="M2.5 15V5A1.5 1.5 0 0 1 4 3.5H7.4L9.4 6H16A1.5 1.5 0 0 1 17.5 7.500V15A1.500 1.500 0 0 1 16 16.500H4A1.500 1.500 0 0 1 2.500 15Z"/>`,
	"projects": `<path d="M3 7.500H17V15.500A1 1 0 0 1 16 16.500H4A1 1 0 0 1 3 15.500ZM5 5H15M7 2.500H13"/>`,
	"problems": `<path d="M10 3L17.500 16.500H2.500ZM10 8V12M10 14V14.300"/>`,
	"git":      `<circle cx="5.500" cy="4.500" r="2"/><circle cx="5.500" cy="15.500" r="2"/><circle cx="14.500" cy="7" r="2"/><path d="M5.500 6.500V13.500M14.500 9C14.500 12 10 11 6 13.500"/>`,
	"filter":   `<path d="M3.500 5H16.500L11.700 10.600V16L8.300 14.300V10.600Z"/>`,
	"search":   `<circle cx="8.700" cy="8.700" r="5.400"/><path d="M12.700 12.700L17 17"/>`,
	"settings": `<path d="M3 6H8.500M12.500 6H17M3 14H6.500M10.500 14H17"/><circle cx="10.500" cy="6" r="2"/><circle cx="8.500" cy="14" r="2"/>`,
	"play":     `<path d="M6 3.800L15.500 10L6 16.200Z"/>`,
	"stop":     `<path d="M5.500 5.500H14.500V14.500H5.500Z"/>`,
	"more":     `<path d="M10 4.500V4.700M10 9.900V10.100M10 15.300V15.500" stroke-width="2"/>`,
	"moreH":    `<path d="M4.500 10H4.700M9.900 10H10.100M15.300 10H15.500" stroke-width="2"/>`,
	"hide":     `<path d="M4 10H16"/>`,
	"close":    `<path d="M5.500 5.500L14.500 14.500M14.500 5.500L5.500 14.500"/>`,
	"max":      `<path d="M5 5H15V15H5Z"/>`,
	"restore":  `<path d="M4.500 7.500H12.500V15.500H4.500ZM7.500 7.500V4.500H15.500V12.500H12.500"/>`,
	"down":     `<path d="M5.500 8L10 12.500L14.500 8"/>`,
	"right":    `<path d="M8 5.500L12.500 10L8 14.500"/>`,
	"refresh":  `<path d="M16 10A6 6 0 1 1 13.800 5.300M14 2.500V5.700H10.800"/>`,
	"collapse": `<path d="M4 10H16M7 3.500L10 6.500L13 3.500M7 16.500L10 13.500L13 16.500"/>`,
	"plus":     `<path d="M10 4V16M4 10H16"/>`,
	"check":    `<path d="M4.500 10.500L8.500 14.500L15.500 6"/>`,
	"file":     `<path d="M5.500 2.500H11.500L15.500 6.500V17.500H5.500ZM11.500 2.500V6.500H15.500"/>`,
	"code":     `<path d="M7 5.500L2.800 10L7 14.500M13 5.500L17.200 10L13 14.500"/>`,
	"text":     `<path d="M5 5.500H15M5 10H15M5 14.500H11"/>`,
	"image":    `<path d="M3.500 4.500H16.500V15.500H3.500ZM3.500 13L8 9L11.500 12.500L13.500 10.800L16.500 13.500M12.500 7.500V7.700"/>`,
	"error":    `<circle cx="10" cy="10" r="6.500"/><path d="M10 6.500V10.800M10 13.300V13.500"/>`,
	"warning":  `<path d="M10 3.500L17 16H3ZM10 8V11.800M10 13.800V14"/>`,
	"info":     `<circle cx="10" cy="10" r="6.500"/><path d="M10 9.200V13.500M10 6.500V6.700"/>`,
	"tag":      `<path d="M3.500 9.800V3.500H9.800L16.500 10.200L10.200 16.500ZM7 6.900V7.100"/>`,
	"diff":     `<path d="M10 3.500V10.500M6.500 7H13.500M6.500 15H13.500"/>`,
	"prev":     `<path d="M5.500 12.500L10 8L14.500 12.500"/>`,
	"splitR":   `<path d="M3.500 4.500H16.500V15.500H3.500ZM10 4.500V15.500"/>`,
	"splitD":   `<path d="M3.500 4.500H16.500V15.500H3.500ZM3.500 10H16.500"/>`,
	"save":     `<path d="M3.500 3.500H13.500L16.500 6.500V16.500H3.500ZM6.500 3.500V7H12V3.500M6 16.500V11.500H14V16.500"/>`,
	"up":       `<path d="M10 16V4.500M5.500 9L10 4.500L14.500 9"/>`,
}

var iconCache = map[string]*render.SVG{}

func mustSVG(doc string) *render.SVG {
	s, err := render.ParseSVG([]byte(doc))
	if err != nil {
		panic(err)
	}
	return s
}

// HasIcon reports whether an icon has that name: one of the workbench's
// own (files, projects, problems, git, search, settings, play, plus, check,
// refresh, collapse, close, file, code, text, image, error, warning, info,
// up, down, right, and others), or a registered one.
func HasIcon(name string) bool { return iconBodies[name] != "" || badges[name].letters != "" }

// RegisterIcon adds an icon, for every workbench of the program: SVG shapes in a 20x20 box, drawn as outlines
// in the colour of the place they are used.
func RegisterIcon(name, body string) error {
	if _, err := render.ParseSVG([]byte(iconDoc(body, "#ffffff"))); err != nil {
		return fmt.Errorf("workbench: icon %q: %w", name, err)
	}
	iconBodies[name] = body
	clear(iconCache)
	return nil
}

func iconDoc(body, color string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="none" stroke="` + color +
		`" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`
}

// Icon is an icon at a size in a colour. An unknown name draws a file.
func Icon(name string, size float32, c ui.RGBA) ui.Element {
	if b, ok := badges[name]; ok {
		return b.view(size, c.A)
	}
	s := iconCache[name]
	if s == nil {
		body := iconBodies[name]
		if body == "" {
			body = iconBodies["file"]
		}
		s = mustSVG(iconDoc(body, "#ffffff"))
		iconCache[name] = s
	}
	return ui.SVG(s, size, size).Tint(c)
}
