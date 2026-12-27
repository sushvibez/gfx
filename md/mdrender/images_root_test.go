package mdrender

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestImagesRoot: with a Root nothing outside it is read or fetched.
func TestImagesRoot(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	asked := 0
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; _, _ = w.Write(b.Bytes()) }))
	defer web.Close()
	top := t.TempDir()
	root := filepath.Join(top, "root")
	for _, p := range []string{filepath.Join(top, "out.png"), filepath.Join(root, "in.png"), filepath.Join(root, "docs", "x.png")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	im := NewImages(filepath.Join(root, "docs"))
	im.Root = root
	for dest, want := range map[string]bool{
		"x.png": true, "../in.png": true, "../../out.png": false, filepath.Join(top, "out.png"): false,
		"file://" + filepath.Join(top, "out.png"): false, `\\server\share\x.png`: false, "//server/share/x.png": false,
		web.URL + "/x.png": false, "none.png": false,
	} {
		if _, _, ok := im.Size(dest); ok != want {
			t.Errorf("%s: shown %v, want %v (%v)", dest, ok, want, im.Err(dest))
		}
	}
	im.Wait()
	if asked != 0 {
		t.Error("a picture was fetched")
	}
}
