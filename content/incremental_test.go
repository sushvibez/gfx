package content

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Roadmap G-08: editing a texture re-cooks the texture and what depends
// on it, and reuses everything else.
func TestIncrementalCook(t *testing.T) {
	root, out := fixture(t), t.TempDir()
	_, rep, err := CookReport(root, out, Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Cooked) != 4 || len(rep.Reused) != 0 {
		t.Fatalf("first cook: %+v", rep)
	}
	before := tree(t, out)

	// Nothing changed: everything reused, the output tree identical.
	_, rep, err = CookReport(root, out, Options{Profile: "desktop"})
	if err != nil || len(rep.Cooked) != 0 || len(rep.Reused) != 4 {
		t.Fatalf("unchanged cook: %+v %v", rep, err)
	}
	if !sameTree(before, tree(t, out)) {
		t.Fatal("a cook that reused everything changed the output")
	}

	// Edit the texture: it and the mesh that uses it are cooked again.
	img, _ := os.ReadFile(filepath.Join(root, "textures", "brick.png"))
	write(t, root, "textures/brick.png", append(img[:len(img):len(img)], 0))
	m, rep, err := CookReport(root, out, Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(rep.Cooked)
	if want := []string{"meshes/box.gltf", "textures/brick.png"}; !slices.Equal(rep.Cooked, want) || len(rep.Reused) != 2 {
		t.Fatalf("after editing the texture: cooked %v reused %v, want %v cooked", rep.Cooked, rep.Reused, want)
	}
	// The unrelated outputs are byte-for-byte the files they were.
	after := tree(t, out)
	unused := entry(t, m, "textures/unused.png").Outputs[0].Path
	if !bytes.Equal(before[unused], after[unused]) {
		t.Fatal("an unrelated output changed")
	}

	// An output deleted on disk is cooked again, though its hash matches.
	os.Remove(filepath.Join(out, filepath.FromSlash(unused)))
	_, rep, err = CookReport(root, out, Options{Profile: "desktop"})
	if err != nil || !slices.Equal(rep.Cooked, []string{"textures/unused.png"}) {
		t.Fatalf("missing output: cooked %v (%v)", rep.Cooked, err)
	}
	// Full ignores the previous manifest; so does another profile.
	if _, rep, _ := CookReport(root, out, Options{Profile: "desktop", Full: true}); len(rep.Cooked) != 4 {
		t.Fatalf("Full cooked %v", rep.Cooked)
	}
	if _, rep, _ := CookReport(root, out, Options{Profile: "web"}); len(rep.Cooked) != 4 {
		t.Fatalf("a profile change cooked %v", rep.Cooked)
	}
}

// A malformed source names its path and the output directory is left
// exactly as the last good cook wrote it.
func TestMalformedSourceKeepsLastGood(t *testing.T) {
	root, out := fixture(t), t.TempDir()
	if _, err := Cook(root, out, Options{Profile: "desktop"}); err != nil {
		t.Fatal(err)
	}
	good := tree(t, out)
	for _, c := range []struct {
		rel, data, mention string
	}{
		{"textures/brick.png", "not a png at all", "textures/brick.png"},
		{"meshes/box.gltf", `{"images": [`, "meshes/box.gltf"},
	} {
		orig, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.rel)))
		// An edit to a GOOD asset in the same cook must not land either.
		unusedOrig, _ := os.ReadFile(filepath.Join(root, "textures", "unused.png"))
		write(t, root, "textures/unused.png", append(unusedOrig[:len(unusedOrig):len(unusedOrig)], 7))
		write(t, root, c.rel, []byte(c.data))
		_, err := Cook(root, out, Options{Profile: "desktop"})
		if err == nil || !strings.Contains(err.Error(), c.mention) {
			t.Fatalf("%s: error %v does not name the source", c.rel, err)
		}
		if !sameTree(good, tree(t, out)) {
			t.Fatalf("%s: a failed cook changed the output directory", c.rel)
		}
		write(t, root, c.rel, orig)
		write(t, root, "textures/unused.png", unusedOrig)
	}
}

func sameTree(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !bytes.Equal(v, b[k]) {
			return false
		}
	}
	return true
}
