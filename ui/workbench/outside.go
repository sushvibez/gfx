package workbench

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// openOutside and showOutside are the system's; tests put their own here.
var (
	openOutside = app.OpenFile
	showOutside = app.ShowFile
)

// OpenOutside opens a file in the program the system has for it. What would
// run is shown in the file manager instead.
func (s *Workbench) OpenOutside(path string) {
	if app.RunsCode(path) {
		s.ShowOutside(path)
		return
	}
	if err := openOutside(path); err != nil {
		s.Say("Could not open " + filepath.Base(path) + ": " + err.Error())
	}
}

// ShowOutside shows a file in the system's file manager.
func (s *Workbench) ShowOutside(path string) {
	if err := showOutside(path); err != nil {
		s.Say("Could not show " + filepath.Base(path) + ": " + err.Error())
	}
}

func managerName() string {
	if runtime.GOOS == "windows" {
		return "Explorer"
	}
	return "the file manager"
}

func showLabel() string { return "Show in " + managerName() }

// outsideItems are the ways to a file's contents through other programs. A
// file that would be run is not offered to be opened.
func (s *Workbench) outsideItems(path string) []MenuItem {
	show := MenuItem{Label: showLabel(), Icon: "files", Run: func() { s.ShowOutside(path) }}
	if app.RunsCode(path) {
		return []MenuItem{show}
	}
	return []MenuItem{{Label: "Open in another program", Icon: "play", Run: func() { s.OpenOutside(path) }}, show}
}

// Choices is Empty with several buttons, the first of them the one to take:
// a pane's page for a file that could not be shown.
func (s *Workbench) Choices(title, hint string, items ...MenuItem) ui.Element {
	c := s.colors
	w := float32(320)
	if s.partW > 0 {
		w = max(min(w, s.partW-24), 40)
	}
	says := func(text string, color ui.RGBA) ui.Element { // screen readers read it too
		return ui.Div().Access(ui.Access{Role: ui.RoleStaticText, Name: text, Checked: -1, Expanded: -1}).Children(ui.Wrapped(text, color, w).SizePx(fontPx).Center())
	}
	col := ui.Div().Col().Grow().Padding(24, 12, 24, 12).Gap(8).JustifyCenter().ItemsCenter().Children(says(title, c.Text), says(hint, c.Muted), ui.Div().H(4))
	for i, it := range items {
		if i > 0 {
			col.Children(s.outlineButton("", it.Label, it.Run))
			continue
		}
		col.Children(ui.Div().Row().H(28).PadXY(12, 0).Rounded(5).ItemsCenter().Bg(c.Accent).OnClick(it.Run).
			Role(ui.RoleButton, it.Label).Children(s.text(it.Label, c.OnAccent)))
	}
	return col
}

var kinds = []struct{ name, exts string }{
	{"Video", ".mp4 .m4v .mov .mkv .avi .webm .wmv .mpg .mpeg .flv .3gp"},
	{"Sound", ".mp3 .wav .flac .ogg .opus .m4a .aac .wma .mid"},
	{"Picture", ".tif .tiff .heic .heif .avif .psd .ico .raw .cr2 .nef .dng .xcf .webp .bmp"},
	{"Archive", ".zip .7z .rar .gz .tgz .xz .bz2 .zst .tar"},
	{"Program", ".exe .com .msi .dll .so .dylib .sys .appimage .wasm"},
	{"Text document", ".doc .docx .odt .rtf .pages"},
	{"Spreadsheet", ".xls .xlsx .xlsm .ods .numbers"},
	{"Presentation", ".ppt .pptx .odp .key"},
	{"Font", ".ttf .otf .ttc .woff .woff2"},
	{"3D model", ".stl .3mf .obj .fbx .glb .blend .step .stp .iges .igs .ply .gltf .amf .wrl"},
	{"Drawing", ".dxf .dwg"},
	{"Database", ".db .sqlite .sqlite3 .mdb .accdb"},
	{"Shortcut", ".lnk"},
}

// namedBinary: the name is that of a kind of file that is no text.
func namedBinary(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case "", ".obj", ".step", ".stp", ".iges", ".igs", ".gltf", ".amf", ".wrl", ".dxf", ".rtf": // of the kinds above, but text
		return false
	case ".png", ".jpg", ".jpeg", ".gif", ".pdf":
		return true
	}
	return slices.ContainsFunc(kinds, func(k struct{ name, exts string }) bool { return slices.Contains(strings.Fields(k.exts), ext) })
}

// kindName is a file's kind in words, by its name.
func kindName(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	for _, k := range kinds {
		if slices.Contains(strings.Fields(k.exts), ext) {
			return k.name + " (" + ext[1:] + ")"
		}
	}
	if len(ext) > 1 {
		return strings.ToUpper(ext[1:]) + " file"
	}
	return "File without a known kind"
}
