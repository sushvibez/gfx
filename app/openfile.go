package app

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// ErrRunsCode is OpenFile's answer for a file that would be run.
var ErrRunsCode = errors.New("app: opening this file would run it")

// runsCode are the kinds of file that the system, or an interpreter it has
// been told of, runs when they are opened, or that point to something else to
// run. The system's own list is asked too where there is one.
var runsCode = strings.Fields(`.appimage .application .appref-ms .appx .appxbundle .bash .bat .chm .cmd .com .command .cpl .deb
	.desktop .diagcab .dll .exe .fish .gadget .hta .inf .jar .jnlp .js .jse .library-ms .lnk .msc .msi .msix .msixbundle .msp .mst
	.pif .pl .ps1 .psc1 .psd1 .psm1 .py .pyc .pyw .pyz .rb .reg .rpm .run .scf .scr .search-ms .settingcontent-ms .sh .sys .theme .url .vb
	.vbe .vbs .website .ws .wsc .wsf .wsh .xbap .zsh`)

// RunsCode reports whether opening a file the way a double click in a file
// manager does may run it, or something it points to: a program, a script, an
// installer, a link. It goes by the name, and on Unix by the file's own
// permission too.
func RunsCode(path string) bool {
	// Windows leaves out dots and spaces at the end of a name.
	ext := strings.ToLower(filepath.Ext(strings.TrimRight(filepath.Base(path), ". ")))
	return slices.Contains(runsCode, ext) || systemRuns(path, ext)
}

// OpenFile opens a file with the program the system has for its kind. It
// refuses what RunsCode names: offer ShowFile for that.
func OpenFile(path string) error {
	if RunsCode(path) {
		return ErrRunsCode
	}
	return openFile(path)
}

// ShowFile shows a file, selected, in the system's file manager.
func ShowFile(path string) error { return showFile(path) }
