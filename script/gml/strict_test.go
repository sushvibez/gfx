package gml

import (
	"errors"
	"go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestStrictDiagnostics: the fixture's mistakes are reported with their
// code, file, line and column, through an inline component, a sibling
// file component and a module's qmldir type, and nothing else is.
func TestStrictDiagnostics(t *testing.T) {
	// The document is named with the platform's separator, as the paths
	// the validator derives for its components are: named with "/" on
	// Windows, its findings kept that spelling and sorted ahead of
	// Card.qml's.
	main := filepath.Join("testdata", "strict", "Main.qml")
	ds, err := Validate(main)
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join("testdata", "strict", "Card.qml")
	fancy := filepath.Join("testdata", "strict", "widgets", "Fancy.qml")
	want := []struct {
		path      string
		line, col int
		code      string
		msg       string
	}{
		{card, 10, 9, DiagUnknownMember, `"heigth"`},                    // inside a sibling file component
		{main, 12, 29, DiagUnknownMember, `"colr"`},                     // inside an inline component
		{main, 18, 16, DiagUnknownMember, `Card has no member "titel"`}, // on a file component's use
		{main, 20, 17, DiagBadHandler, `Badge has no signal "taped"`},   // the inline component's signal misspelt
		{main, 25, 13, DiagBadHandler, `no signal "clikced"`},
		{main, 27, 13, DiagBadHandler, `no property "txt"`},
		{main, 28, 13, DiagBadHandler, `upper-case`},
		{main, 33, 9, DiagUnknownType, `"Gadget"`},
		{fancy, 5, 17, DiagUnknownMember, `"colour"`}, // inside an imported module's type
		{fancy, 6, 5, DiagUnknownType, `"Widget"`},
	}
	if len(ds) != len(want) {
		t.Errorf("%d diagnostics, want %d:\n%v", len(ds), len(want), ds)
	}
	for i, w := range want {
		if i >= len(ds) {
			break
		}
		d := ds[i]
		if d.Path != w.path || d.Line != w.line || d.Col != w.col || d.Code != w.code || !strings.Contains(d.Msg, w.msg) {
			t.Errorf("diagnostic %d = %v, want %s:%d:%d: %s: …%s…", i, d, w.path, w.line, w.col, w.code, w.msg)
		}
	}
}

// TestStrictTable: one document per rule, each code at its location.
func TestStrictTable(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string // "line:col code", in order
	}{
		{"valid", `Rectangle { width: 10; color: "red"; onWidthChanged: {}; anchors.fill: parent; Layout.fillWidth: true }`, nil},
		{"unknown type", "Item {\n  Gizmo { }\n}", []string{"2:3 unknown-type"}},
		{"unknown member", "Text {\n    txet: \"a\"\n}", []string{"2:5 unknown-member"}},
		{"unknown group", "Rectangle { bordr.width: 2 }", []string{"1:13 unknown-member"}},
		{"bad handler", "MouseArea { onClick: {} }", []string{"1:13 bad-handler"}},
		{"changed handler", "Slider { onValueChanged: {}; onValuChanged: {} }", []string{"1:30 bad-handler"}},
		{"lower-case handler", "Timer { ontriggered: {} }", []string{"1:9 bad-handler"}},
		{"declared members", "Item { property int n; signal hit(); n: 2; onNChanged: {}; onHit: {} }", nil},
		{"nested children", "Column {\n  Row {\n    Label { textt: \"x\" }\n  }\n}", []string{"3:13 unknown-member"}},
		{"element value", "ListView { delegate: Text { txt: 1 } }", []string{"1:29 unknown-member"}},
		{"list value", "Item { states: [ Stat { } ] }", []string{"1:18 unknown-type"}},
		{"open type", "ParticleSystem { anything: 1; onWhatever: {} }", nil},
		{"attached", "Item { Component.onCompleted: {}; Keys.onPressed: {}; ToolTip.text: \"t\" }", nil},
		{"parse error", "Item {\n  width: \n}", []string{"2:10 parse"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds := ValidateString(c.src, "doc.qml")
			var got []string
			for _, d := range ds {
				got = append(got, strconv.Itoa(d.Line)+":"+strconv.Itoa(d.Col)+" "+d.Code)
				if d.Path != "doc.qml" {
					t.Errorf("path %q", d.Path)
				}
			}
			if strings.Join(got, ", ") != strings.Join(c.want, ", ") {
				t.Errorf("got %v, want %v\n%v", got, c.want, ds)
			}
		})
	}
}

// TestStrictLenientHostsUnchanged: the loaders hosts already use still
// load and build a document strict validation rejects; LoadChecked
// refuses it with the diagnostics.
func TestStrictLenientHostsUnchanged(t *testing.T) {
	src := "Rectangle { width: 40; height: 20; widht: 10; onClickd: {} }"
	if ds := ValidateString(src, "x.qml"); len(ds) != 2 {
		t.Fatalf("diagnostics %v", ds)
	}
	// A .qml file loads in QML's lenient mode and builds as before.
	lenient := filepath.Join(t.TempDir(), "page.qml")
	if err := os.WriteFile(lenient, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Load(lenient, NewEnv())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	u := ui.New(nil, nil, d.View())
	u.Layout(100, 100)
	if d.buildErr != nil {
		t.Fatalf("lenient build: %v", d.buildErr)
	}

	if _, err := Load("testdata/strict/Main.qml", NewEnv()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, err = LoadChecked("testdata/strict/Main.qml", NewEnv())
	var ds Diagnostics
	if !errors.As(err, &ds) || len(ds) != 10 {
		t.Fatalf("LoadChecked error %v", err)
	}
	if !strings.Contains(err.Error(), "Card.qml:10:9: unknown-member") {
		t.Errorf("error text:\n%v", err)
	}
	clean := filepath.Join(t.TempDir(), "ok.qml")
	if err := os.WriteFile(clean, []byte("Item { width: 10 }"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadChecked(clean, NewEnv()); err != nil {
		t.Errorf("LoadChecked of a clean file: %v", err)
	}
}

// TestStrictParityCorpusClean: the parity corpus — real QML that Qt runs —
// raises nothing, so the metadata does not reject what Qt accepts.
func TestStrictParityCorpusClean(t *testing.T) {
	files, _ := filepath.Glob("testdata/parity/*/*.qml")
	if len(files) == 0 {
		t.Fatal("no corpus files")
	}
	for _, f := range files {
		ds, err := Validate(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			t.Errorf("%v", d)
		}
	}
}

// TestStrictKnownTypesCoverBuilder: every element type name the package's
// code dispatches on is a known type, so strict validation never reports
// a type the builder handles.
func TestStrictKnownTypesCoverBuilder(t *testing.T) {
	fset := gotoken.NewFileSet()
	names, _ := filepath.Glob("*.go")
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := goparser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	isTypeName := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name == "typeName"
		case *ast.SelectorExpr:
			return x.Sel.Name == "typeName"
		}
		return false
	}
	lit := func(e ast.Expr) (string, bool) {
		l, ok := e.(*ast.BasicLit)
		if !ok || l.Kind != gotoken.STRING {
			return "", false
		}
		s, err := strconv.Unquote(l.Value)
		return s, err == nil && s != "" && s[0] >= 'A' && s[0] <= 'Z'
	}
	seen := 0
	check := func(s string) {
		seen++
		if builtinType(s) == nil {
			t.Errorf("the builder handles %q but typeinfo.go does not know it", s)
		}
	}
	{
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BinaryExpr:
					if x.Op == gotoken.EQL && isTypeName(x.X) {
						if s, ok := lit(x.Y); ok {
							check(s)
						}
					}
				case *ast.SwitchStmt:
					if x.Tag != nil && isTypeName(x.Tag) {
						for _, c := range x.Body.List {
							for _, e := range c.(*ast.CaseClause).List {
								if s, ok := lit(e); ok {
									check(s)
								}
							}
						}
					}
				}
				return true
			})
		}
	}
	if seen < 200 {
		t.Errorf("found only %d type names; the scan is broken", seen)
	}
}
