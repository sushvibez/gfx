package content

import "testing"

func TestReviewG07DependencyIdentityInvalidatesCook(t *testing.T) {
	root := t.TempDir()
	const mesh = "meshes/box.gltf"
	const texture = "meshes/box.bin"
	write(t, root, texture, []byte{1, 2, 3, 4})
	write(t, root, mesh, []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":4,"uri":"box.bin"}]}`))
	before, err := Cook(root, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	oldMesh, oldTex := entry(t, before, mesh), entry(t, before, texture)
	// Replace only the texture identity, as when an asset is recreated at
	// the old path with identical bytes but a different sidecar.
	newID := PathID("replacement/box.bin")
	write(t, root, texture+".meta", []byte(`{"version":1,"id":"`+newID.String()+`"}`))
	after, err := Cook(root, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	newMesh, newTex := entry(t, after, mesh), entry(t, after, texture)
	if oldTex.ID == newTex.ID || oldTex.SourceHash != newTex.SourceHash {
		t.Fatalf("fixture did not replace only the identity: before %+v, after %+v", oldTex, newTex)
	}
	if oldMesh.DepsHash == newMesh.DepsHash {
		t.Errorf("mesh dependency hash %v stayed the same after a referenced identity changed", oldMesh.DepsHash)
	}
	if oldMesh.Outputs[0].Hash == newMesh.Outputs[0].Hash {
		t.Error("cooked mesh did not rewrite the changed content ID")
	}
}
