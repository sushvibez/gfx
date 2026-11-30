// Command gmlcheck runs the .gml engine's strict validation (roadmap
// UI-17) over files and directories, for editors and CI (roadmap UI-28):
//
//	go run github.com/sushvibez/gfx/script/cmd/gmlcheck [-json] path...
//
// A directory is searched for .gml and .qml files (sorted, recursively).
// Each file is validated with the components it uses; a finding reached
// from several files is reported once. Text output is one finding a line,
// path:line:col: code: message; -json writes one object with the files
// checked and every finding with its location. The exit status is 0 with
// no findings, 1 with findings, and 2 when the arguments or a file cannot
// be read.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sushvibez/gfx/script/gml"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// Finding is one diagnostic in the JSON report.
type Finding struct {
	Code string `json:"code"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Msg  string `json:"message"`
}

// Report is the JSON output.
type Report struct {
	Files    []string  `json:"files"`
	Findings []Finding `json:"findings"`
	Errors   int       `json:"errors"`
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gmlcheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "write a JSON report")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 0 {
		fmt.Fprintln(stderr, "gmlcheck: name files or directories to check")
		return 2
	}
	var files []string
	for _, p := range flags.Args() {
		fi, err := os.Stat(p)
		if err != nil {
			fmt.Fprintln(stderr, "gmlcheck:", err)
			return 2
		}
		if !fi.IsDir() {
			files = append(files, filepath.ToSlash(p))
			continue
		}
		err = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ext := strings.ToLower(filepath.Ext(q)); !d.IsDir() && (ext == ".gml" || ext == ".qml") {
				files = append(files, filepath.ToSlash(q))
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(stderr, "gmlcheck:", err)
			return 2
		}
	}
	sort.Strings(files)
	seen := map[Finding]bool{}
	rep := Report{Files: files, Findings: []Finding{}}
	for _, f := range files {
		ds, err := gml.Validate(f)
		if err != nil {
			fmt.Fprintln(stderr, "gmlcheck:", err)
			return 2
		}
		for _, d := range ds {
			x := Finding{Code: d.Code, Path: filepath.ToSlash(d.Path), Line: d.Line, Col: d.Col, Msg: d.Msg}
			if !seen[x] {
				seen[x] = true
				rep.Findings = append(rep.Findings, x)
			}
		}
	}
	sort.SliceStable(rep.Findings, func(i, j int) bool {
		a, b := rep.Findings[i], rep.Findings[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	rep.Errors = len(rep.Findings)
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", " ")
		enc.Encode(rep)
	} else {
		for _, x := range rep.Findings {
			fmt.Fprintf(stdout, "%s:%d:%d: %s: %s\n", x.Path, x.Line, x.Col, x.Code, x.Msg)
		}
		fmt.Fprintf(stderr, "gmlcheck: %d file(s), %d finding(s)\n", len(files), rep.Errors)
	}
	if rep.Errors > 0 {
		return 1
	}
	return 0
}
