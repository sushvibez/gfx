package table

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFiles reads the tables of a folder, by hand: TABLE_FILES is the folder.
// It says what each was taken for, and compares UTF-8 with Go's own reader.
func TestFiles(t *testing.T) {
	dir := os.Getenv("TABLE_FILES")
	if dir == "" {
		t.Skip("TABLE_FILES is not set")
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		d, err := Read(data, Options{Tabs: filepath.Ext(f.Name()) != ".csv"})
		if err != nil {
			t.Errorf("%s: %v", f.Name(), err)
			continue
		}
		t.Logf("%s: %d rows, %d columns by %s, %s, titles %v, %q", f.Name(), d.Rows(), d.Cols, sepName(d.Sep), d.Encoding, d.Titled(), d.notes())
		if d.Rows() > 1 {
			t.Logf("    %q", all(&Data{text: d.text, quote: d.quote, rows: d.rows[:3], cells: d.cells}))
		}
		if d.quote != '"' || d.Encoding != "UTF-8" || strings.HasPrefix(d.text, "sep=") {
			continue
		}
		r := csv.NewReader(strings.NewReader(d.text))
		r.Comma, r.FieldsPerRecord = rune(d.Sep), -1
		want, err := r.ReadAll()
		if err != nil {
			t.Logf("    Go's reader: %v", err)
			continue
		}
		if fmt.Sprintf("%q", all(d)) != fmt.Sprintf("%q", want) {
			t.Errorf("%s is not what Go's reader finds", f.Name())
		}
	}
}
