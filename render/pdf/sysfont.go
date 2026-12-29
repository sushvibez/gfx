package pdf

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

// SystemFont is an Options.Font that looks among the fonts that come with the
// system for one with the measures the PDF counts on, such as Arial for
// Helvetica, and ends with the Go fonts. It reads a file once.
func SystemFont(w Want) []byte {
	i := 0 // the style
	if w.Bold {
		i |= 1
	}
	if w.Italic {
		i |= 2
	}
	var names []string
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		file := [4]string{"arial", "arialbd", "ariali", "arialbi"}[i]
		low := strings.ToLower(w.Name)
		switch {
		case strings.HasPrefix(low, "wingdings"):
			file = map[bool]string{true: "wingding"}[low == "wingdings" || low == "wingdings-regular"]
		case strings.HasPrefix(low, "webdings"):
			file = "webdings"
		case w.Name == "Symbol" || w.Name == "ZapfDingbats":
			// By their characters: this one has the Greek and the signs.
			names = append(names, filepath.Join(root, "Fonts", "seguisym.ttf"))
		case w.Mono:
			file = [4]string{"cour", "courbd", "couri", "courbi"}[i]
		case w.Serif:
			file = [4]string{"times", "timesbd", "timesi", "timesbi"}[i]
		}
		if file == "" {
			return nil
		}
		names = append(names, filepath.Join(root, "Fonts", file+".ttf"))
	case "linux":
		family, dejavu := "LiberationSans", "DejaVuSans"
		switch {
		case w.Mono:
			family, dejavu = "LiberationMono", "DejaVuSansMono"
		case w.Serif:
			family, dejavu = "LiberationSerif", "DejaVuSerif"
		}
		style := [4]string{"-Regular", "-Bold", "-Italic", "-BoldItalic"}[i]
		for _, dir := range []string{"/usr/share/fonts/truetype/liberation", "/usr/share/fonts/truetype/liberation2", "/usr/share/fonts/liberation"} {
			names = append(names, dir+"/"+family+style+".ttf")
		}
		names = append(names, "/usr/share/fonts/truetype/dejavu/"+dejavu+".ttf")
	}
	for _, n := range names {
		if b := fontFileAt(n); b != nil {
			return b
		}
	}
	switch {
	case w.Mono:
		return gomono.TTF
	case w.Bold:
		return gobold.TTF
	}
	return goregular.TTF
}

var systemFonts struct {
	sync.Mutex
	files map[string][]byte
}

func fontFileAt(name string) []byte {
	systemFonts.Lock()
	defer systemFonts.Unlock()
	if b, ok := systemFonts.files[name]; ok {
		return b
	}
	b, err := os.ReadFile(name)
	if err != nil {
		b = nil
	}
	if systemFonts.files == nil {
		systemFonts.files = map[string][]byte{}
	}
	systemFonts.files[name] = b
	return b
}
