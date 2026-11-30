package content

import "testing"

func TestReviewG09CopiedHandleDoesNotReleaseAnotherLease(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	write(t, root, "one.bin", []byte("payload"))
	m, err := Cook(root, out, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := OpenPack(out)
	if err != nil {
		t.Fatal(err)
	}
	entry := m.Entries[0]
	a, err := p.Acquire(entry.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Acquire(entry.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	copyOfA := *a
	a.Release()
	copyOfA.Release()
	if got := p.Live()[entry.Outputs[0].Path]; got != 1 {
		t.Errorf("releasing the same lease twice left %d live references, want 1 for the second acquisition", got)
	}
	b.Release()
	if len(p.Live()) != 0 {
		t.Errorf("references survived the final release: %v", p.Live())
	}
}
