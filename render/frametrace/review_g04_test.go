package frametrace

import (
	"bytes"
	"testing"
)

func TestReviewG04RejectsTrailingClosingDelimiter(t *testing.T) {
	r := New(Options{})
	var out bytes.Buffer
	if err := r.WriteJSONL(&out); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"]\n", "}\n"} {
		if _, _, err := ReadJSONL(bytes.NewReader(append(bytes.Clone(out.Bytes()), suffix...))); err == nil {
			t.Errorf("accepted trailing non-frame data %q", suffix)
		}
	}
}
