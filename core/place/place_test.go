package place

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFind(t *testing.T) {
	for _, x := range []struct {
		text string
		want []Place // without From and To
	}{
		{`cmd\x\main.go:12:5: undefined: y`, []Place{{Path: `cmd\x\main.go`, Line: 12, Column: 5}}},
		{"# example.com/x\t./main.go:7", []Place{{Path: "./main.go", Line: 7}}},
		{"\tC:/My Files/x/main.go:8 +0x1d", []Place{{Path: "C:/My Files/x/main.go", Line: 8}}},
		{"\t/home/a b/main.go:8 +0x1d", []Place{{Path: "/home/a b/main.go", Line: 8}}},
		{"    main_test.go:31: got 3, want 4", []Place{{Path: "main_test.go", Line: 31}}},
		{"src/app.ts(3,7): error TS2304: Cannot find name 'x'.", []Place{{Path: "src/app.ts", Line: 3, Column: 7}}},
		{"src/app.tsx:3:7 - error TS2304", []Place{{Path: "src/app.tsx", Line: 3, Column: 7}}},
		{`    at run (C:\a b\server.js:10:15)`, []Place{{Path: `C:\a b\server.js`, Line: 10, Column: 15}}},
		{"    at Object.<anonymous> (/srv/a.mjs:1:2)", []Place{{Path: "/srv/a.mjs", Line: 1, Column: 2}}},
		{"    at file:///C:/a%20b/m.mjs:4:5", []Place{{Path: "C:/a b/m.mjs", Line: 4, Column: 5}}},
		{"    at file:///srv/m.mjs:4:5", []Place{{Path: "/srv/m.mjs", Line: 4, Column: 5}}},
		{`  File "C:\x y\tool.py", line 9, in <module>`, []Place{{Path: `C:\x y\tool.py`, Line: 9}}},
		{" --> src/main.rs:4:9", []Place{{Path: "src/main.rs", Line: 4, Column: 9}}},
		{"thread 'main' panicked at src/main.rs:2:5:", []Place{{Path: "src/main.rs", Line: 2, Column: 5}}},
		{"In file included from a.h:3,", []Place{{Path: "a.h", Line: 3}}},
		{"main.c:3:5: error: expected ';'", []Place{{Path: "main.c", Line: 3, Column: 5}}},
		{`main.cpp(12): error C2065: 'x'`, []Place{{Path: "main.cpp", Line: 12}}},
		{"[server.go:20] a.go:1 b.go:2", []Place{{Path: "server.go", Line: 20}, {Path: "a.go", Line: 1}, {Path: "b.go", Line: 2}}},
		{"pages/[id].tsx:3:1", []Place{{Path: "pages/[id].tsx", Line: 3, Column: 1}}},
		{"Makefile:12: *** missing separator.  Stop.", []Place{{Path: "Makefile", Line: 12}}},
		{"make: *** [Makefile:3: all] Error 1", []Place{{Path: "Makefile", Line: 3}}},
		{"http://localhost:5173/src/a.ts:3:5", nil},
		{"listening on example.com:443, 127.0.0.1:80, 12:30:01", nil},
		{`\\server\share\a.go:3 and //server/share/a.go:3`, nil},
		{"file://server/a.go:3", []Place{{Path: "server/a.go", Line: 3}}},
		{"main.go:0 main.go:99999999999999999999", nil},
	} {
		got := Find(x.text)
		for i, p := range got {
			if s := x.text[p.From:p.To]; !strings.Contains(s, "file:") && !strings.Contains(s, p.Path) {
				t.Errorf("%s: it stands at %q", x.text, s)
			}
			got[i].From, got[i].To = 0, 0
		}
		if !slices.Equal(got, x.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", x.text, got, x.want)
		}
	}
}

func TestFindIsQuick(t *testing.T) {
	for _, s := range []string{strings.Repeat("a", 1<<16) + ":", strings.Repeat("C:/", 1<<14), strings.Repeat("a.go:", 1<<14), strings.Repeat("(", 1<<16)} {
		start := time.Now()
		Find(s)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%.10s...: %v", s, d)
		}
	}
}

func TestIn(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "sub", "a.go")
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{name, "a.go", "./a.go", "sub/a.go"} {
		if got, err := (Place{Path: p}).In("", dir, filepath.Dir(name)); err != nil || got != name {
			t.Errorf("%s: %q, %v", p, got, err)
		}
	}
	none := []string{"b.go", "sub", `\\server\a.go`, "//server/a.go"}
	if runtime.GOOS == "windows" {
		none = append(none, "C:a.go", `\a.go`)
	}
	for _, p := range none {
		if got, err := (Place{Path: p}).In(dir); err == nil {
			t.Errorf("%s: %q", p, got)
		}
	}
}

func TestAmong(t *testing.T) {
	list := []string{"a.go", "x/a.go", "x/ba.go", "y/x/a.go"}
	for name, want := range map[string]int{"a.go": 3, "x/a.go": 2, "./y/x/a.go": 1, "../a.go": 0, "z/a.go": 0} {
		if got := (Place{Path: name}).Among(list); len(got) != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
