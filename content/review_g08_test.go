package content

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestReviewG08IncrementalCookTracksPathToDependencyID(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	const first, second = "mesh/first.bin", "mesh/second.bin"
	const mesh = "mesh/mesh.gltf"
	write(t, root, first, []byte{1, 2, 3, 4})
	write(t, root, second, []byte{1, 2, 3, 4})
	write(t, root, mesh, []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":4,"uri":"first.bin"},{"byteLength":4,"uri":"second.bin"}]}`))
	before, err := Cook(root, out, Options{})
	if err != nil {
		t.Fatal(err)
	}
	firstID, secondID := entry(t, before, first).ID, entry(t, before, second).ID
	write(t, root, first+".meta", []byte(`{"version":1,"id":"`+secondID.String()+`"}`))
	write(t, root, second+".meta", []byte(`{"version":1,"id":"`+firstID.String()+`"}`))

	got, report, err := CookReport(root, out, Options{})
	if err != nil {
		t.Fatal(err)
	}
	cleanOut := t.TempDir()
	want, err := Cook(root, cleanOut, Options{})
	if err != nil {
		t.Fatal(err)
	}
	gotPath, wantPath := entry(t, got, mesh).Outputs[0].Path, entry(t, want, mesh).Outputs[0].Path
	if !bytes.Equal(tree(t, out)[filepath.ToSlash(gotPath)], tree(t, cleanOut)[filepath.ToSlash(wantPath)]) {
		t.Errorf("incremental mesh references differ from clean cook after the IDs at the two dependency paths swapped: %+v", report)
	}
}
